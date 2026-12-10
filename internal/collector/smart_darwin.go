//go:build darwin

package collector

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/shirou/gopsutil/v3/disk"
)

type darwinSPDriveItem struct {
	Name         string `json:"_name"`
	DeviceModel  string `json:"device_model"`
	DeviceSerial string `json:"device_serial"`
	BSDName      string `json:"bsd_name"`
	SizeInBytes  uint64 `json:"size_in_bytes"`
	SMARTStatus  string `json:"smart_status"`
	MediumType   string `json:"spsata_medium_type"`
}

type darwinSPDriveController struct {
	Items []darwinSPDriveItem `json:"_items"`
}

func collectDarwinStorage(nvmeControllers, sataControllers []darwinSPDriveController) []StorageDevice {
	freeByDisk := mapDarwinPartitionFreeSpace()
	seenBSD := make(map[string]bool)
	var devices []StorageDevice

	addFromSP := func(controllers []darwinSPDriveController, defaultIface, defaultMedia string) {
		for _, ctrl := range controllers {
			for _, item := range ctrl.Items {
				bsd := strings.TrimSpace(item.BSDName)
				if bsd == "" || seenBSD[bsd] {
					continue
				}
				seenBSD[bsd] = true

				model := strings.TrimSpace(item.DeviceModel)
				if model == "" {
					model = strings.TrimSpace(item.Name)
				}
				mediaType := defaultMedia
				if item.MediumType != "" {
					lower := strings.ToLower(item.MediumType)
					if strings.Contains(lower, "solid state") {
						mediaType = "SSD"
					} else if strings.Contains(lower, "rotational") {
						mediaType = "HDD"
					}
				}

				devPath := "/dev/" + bsd
				smart := NormalizeOSSMARTString(item.SMARTStatus, "system_profiler")
				dev := StorageDevice{
					DeviceName:   devPath,
					Model:        model,
					SerialNumber: strings.TrimSpace(item.DeviceSerial),
					Interface:    defaultIface,
					MediaType:    mediaType,
					TotalBytes:   item.SizeInBytes,
					FreeBytes:    freeByDisk[bsd],
					SMART:        smart,
				}
				enrichDarwinDriveSMART(&dev)
				devices = append(devices, dev)
			}
		}
	}

	addFromSP(nvmeControllers, "NVMe", "NVMe SSD")
	addFromSP(sataControllers, "SATA", "")

	if len(devices) == 0 {
		// Fallback: probe disk0 via diskutil if system_profiler returned no controllers.
		if duStatus, meta, ok := runDarwinDiskutilInfo("/dev/disk0"); ok && (meta.Model != "" || meta.Capacity > 0) {
			dev := StorageDevice{
				DeviceName: "/dev/disk0",
				Model:      meta.Model,
				Interface:  meta.Interface,
				MediaType:  meta.MediaType,
				TotalBytes: meta.Capacity,
				FreeBytes:  freeByDisk["disk0"],
				SMART:      duStatus,
			}
			enrichDarwinDriveSMART(&dev)
			devices = append(devices, dev)
		}
	}

	if len(devices) == 0 {
		return collectDarwinFallbackPartitions()
	}
	return devices
}

func enrichDarwinDriveSMART(dev *StorageDevice) {
	// 1. Enrich with diskutil info (always present on macOS, works without root).
	if duStatus, meta, ok := runDarwinDiskutilInfo(dev.DeviceName); ok {
		dev.SMART = MergeSMARTStatus(dev.SMART, duStatus)
		if dev.Model == "" && meta.Model != "" {
			dev.Model = meta.Model
		}
		if dev.Interface == "" && meta.Interface != "" {
			dev.Interface = meta.Interface
		}
		if dev.MediaType == "" && meta.MediaType != "" {
			dev.MediaType = meta.MediaType
		}
		if dev.TotalBytes == 0 && meta.Capacity > 0 {
			dev.TotalBytes = meta.Capacity
		}
	}

	// 2. Enrich with smartctl if installed (provides temp, wear/life %, power-on hours, media errors).
	if scStatus, meta, ran := RunSmartctl(dev.DeviceName); ran {
		if scStatus.Available {
			dev.SMART = MergeSMARTStatus(dev.SMART, scStatus)
		} else if !dev.SMART.Available && scStatus.Error != "" {
			dev.SMART = MergeSMARTStatus(dev.SMART, scStatus)
		}
		if dev.Model == "" && meta.Model != "" {
			dev.Model = meta.Model
		}
		if dev.SerialNumber == "" && meta.SerialNumber != "" {
			dev.SerialNumber = meta.SerialNumber
		}
		if dev.Interface == "" && meta.Interface != "" {
			dev.Interface = meta.Interface
		}
		if dev.MediaType == "" && meta.MediaType != "" {
			dev.MediaType = meta.MediaType
		}
		if dev.TotalBytes == 0 && meta.Capacity > 0 {
			dev.TotalBytes = meta.Capacity
		}
	}

	dev.SMART.Evaluate()
}

func runDarwinDiskutilInfo(devPath string) (SMARTStatus, smartDeviceMeta, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), smartCommandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "diskutil", "info", devPath).Output()
	if err != nil || len(out) == 0 {
		return SMARTStatus{}, smartDeviceMeta{}, false
	}
	status, meta := ParseDiskutilInfo(string(out))
	return status, meta, true
}

func mapDarwinPartitionFreeSpace() map[string]uint64 {
	freeByDisk := make(map[string]uint64)
	seen := make(map[string]bool)
	partitions, _ := disk.Partitions(false)
	for _, p := range partitions {
		if !strings.HasPrefix(p.Device, "/dev/disk") || seen[p.Device] {
			continue
		}
		u, err := disk.Usage(p.Mountpoint)
		if err != nil || u.Total == 0 {
			continue
		}
		seen[p.Device] = true
		base := filepath.Base(p.Device) // e.g. disk0s1 or disk3s1s1
		parent := darwinDiskParent(base)
		if u.Free > freeByDisk[parent] {
			// APFS volumes share a single container free pool, so avoid double-counting.
			freeByDisk[parent] = u.Free
		}
	}
	return freeByDisk
}

func darwinDiskParent(base string) string {
	if !strings.HasPrefix(base, "disk") {
		return base
	}
	if idx := strings.Index(base[4:], "s"); idx > 0 {
		return base[:4+idx]
	}
	return base
}

func collectDarwinFallbackPartitions() []StorageDevice {
	var devices []StorageDevice
	partitions, _ := disk.Partitions(false)
	for _, p := range partitions {
		u, err := disk.Usage(p.Mountpoint)
		if err == nil && u.Total > 0 {
			devices = append(devices, StorageDevice{
				DeviceName: p.Device,
				Model:      p.Fstype,
				TotalBytes: u.Total,
				FreeBytes:  u.Free,
				SMART: SMARTStatus{
					Status: SMARTStatusUnavailable,
					Error:  "Mounted volume (no physical disk SMART exposed)",
				},
			})
		}
	}
	return devices
}
