//go:build linux

package collector

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/shirou/gopsutil/v3/disk"
)

const (
	nvmeIoctlAdminCmd = 0xC0484E41
	sgIOIoctl         = 0x2285
	sgDxferNone       = -1
	sgDxferFromDev    = -3
)

type nvmeAdminCmd struct {
	opcode      uint8
	flags       uint8
	rsvd1       uint16
	nsid        uint32
	cdw2        uint32
	cdw3        uint32
	metadata    uint64
	addr        uint64
	metadataLen uint32
	dataLen     uint32
	cdw10       uint32
	cdw11       uint32
	cdw12       uint32
	cdw13       uint32
	cdw14       uint32
	cdw15       uint32
	timeoutMs   uint32
	result      uint32
}

type sgIOHdr struct {
	interfaceID    int32
	dxferDirection int32
	cmdLen         uint8
	mxSbLen        uint8
	iovecCount     uint16
	dxferLen       uint32
	dxferp         uintptr
	cmdp           uintptr
	sbp            uintptr
	timeout        uint32
	flags          uint32
	packID         int32
	usrPtr         uintptr
	status         uint8
	maskedStatus   uint8
	msgStatus      uint8
	sbLenWr        uint8
	hostStatus     uint16
	driverStatus   uint16
	resid          int32
	duration       uint32
	info           uint32
}

func collectLinuxStorage() []StorageDevice {
	freeByDisk := mapLinuxPartitionFreeSpace()
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return collectLinuxFallbackPartitions()
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	var devices []StorageDevice
	for _, entry := range entries {
		name := entry.Name()
		if shouldSkipLinuxBlockDevice(name) {
			continue
		}

		blockDir := filepath.Join("/sys/block", name)
		sectors, err := strconv.ParseUint(readTrimmedFile(filepath.Join(blockDir, "size")), 10, 64)
		if err != nil || sectors == 0 {
			continue
		}

		devPath := "/dev/" + name
		model := readTrimmedFile(filepath.Join(blockDir, "device", "model"))
		vendor := readTrimmedFile(filepath.Join(blockDir, "device", "vendor"))
		if model != "" && vendor != "" && !strings.HasPrefix(strings.ToLower(model), strings.ToLower(vendor)) {
			model = vendor + " " + model
		}
		if model == "" {
			model = name
		}

		serial := readTrimmedFile(filepath.Join(blockDir, "device", "serial"))
		if serial == "" {
			serial = readTrimmedFile(filepath.Join(blockDir, "device", "wwid"))
		}

		iface, mediaType := detectLinuxDriveType(name, blockDir)
		dev := StorageDevice{
			DeviceName:   devPath,
			Model:        model,
			SerialNumber: serial,
			Interface:    iface,
			MediaType:    mediaType,
			TotalBytes:   sectors * 512,
			FreeBytes:    freeByDisk[name],
		}

		dev.SMART = collectLinuxDriveSMART(name, devPath, blockDir, &dev)
		devices = append(devices, dev)
	}

	if len(devices) == 0 {
		return collectLinuxFallbackPartitions()
	}
	return devices
}

func shouldSkipLinuxBlockDevice(name string) bool {
	prefixes := []string{"loop", "ram", "dm-", "md", "zram", "sr", "fd", "nbd", "mtd"}
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func detectLinuxDriveType(name, blockDir string) (iface, mediaType string) {
	switch {
	case strings.HasPrefix(name, "nvme"):
		iface = "NVMe"
		mediaType = "NVMe SSD"
	case strings.HasPrefix(name, "vd"):
		iface = "VirtIO"
		mediaType = "Virtual Disk"
	case strings.HasPrefix(name, "xvd"):
		iface = "Xen"
		mediaType = "Virtual Disk"
	case strings.HasPrefix(name, "mmcblk"):
		iface = "MMC/SD"
		mediaType = "Flash"
	case strings.HasPrefix(name, "pmem"):
		iface = "NVDIMM"
		mediaType = "Persistent Memory"
	default:
		resolved, _ := filepath.EvalSymlinks(blockDir)
		lowerPath := strings.ToLower(resolved)
		switch {
		case strings.Contains(lowerPath, "/usb"):
			iface = "USB"
		case strings.Contains(lowerPath, "/ata"):
			iface = "SATA"
		case strings.Contains(lowerPath, "/sas"):
			iface = "SAS"
		default:
			iface = "SATA/SCSI"
		}

		rot := readTrimmedFile(filepath.Join(blockDir, "queue", "rotational"))
		switch rot {
		case "0":
			mediaType = "SSD"
		case "1":
			mediaType = "HDD"
		}
		if readTrimmedFile(filepath.Join(blockDir, "removable")) == "1" {
			if mediaType == "" {
				mediaType = "Removable"
			}
		}
	}
	return iface, mediaType
}

func collectLinuxDriveSMART(name, devPath, blockDir string, dev *StorageDevice) SMARTStatus {
	if strings.HasPrefix(name, "vd") || strings.HasPrefix(name, "xvd") || strings.HasPrefix(name, "pmem") {
		return SMARTStatus{
			Supported: false,
			Available: false,
			Status:    SMARTStatusUnsupported,
			Source:    "sysfs",
			Error:     "Virtual or memory-backed block device does not expose SMART",
		}
	}

	var status SMARTStatus

	// 1. Try smartctl JSON (most comprehensive when smartmontools is installed).
	if scStatus, meta, ran := RunSmartctl(devPath); ran {
		status = MergeSMARTStatus(status, scStatus)
		applySmartMeta(dev, meta)
	}

	// 2. Native Linux ioctl / nvme-cli fallback when smartctl didn't yield telemetry.
	if !status.Available {
		if strings.HasPrefix(name, "nvme") {
			if ioctlStatus, ok := readLinuxNVMeIoctlSMART(name, devPath); ok {
				status = MergeSMARTStatus(status, ioctlStatus)
			} else if cliStatus, ok := runLinuxNVMeCLI(devPath); ok {
				status = MergeSMARTStatus(status, cliStatus)
			} else if ioctlStatus.Error != "" {
				status = MergeSMARTStatus(status, ioctlStatus)
			}
		} else if !strings.HasPrefix(name, "mmcblk") {
			if ataStatus, ok := readLinuxATASGIO(devPath); ok {
				status = MergeSMARTStatus(status, ataStatus)
			} else if ataStatus.Error != "" {
				status = MergeSMARTStatus(status, ataStatus)
			}
		}
	}

	// 3. Unprivileged sysfs hwmon temperature fallback (drivetemp / nvme hwmon).
	if status.TemperatureC == nil {
		if tempC, ok := readLinuxSysfsDriveTemp(name, blockDir); ok {
			tempStatus := SMARTStatus{
				Supported:    true,
				Available:    true,
				TemperatureC: intPtr(tempC),
				Source:       "sysfs-hwmon",
			}
			status = MergeSMARTStatus(status, tempStatus)
		}
	}

	if status.Status == "" {
		status.Status = SMARTStatusUnavailable
	}
	status.Evaluate()
	return status
}

func applySmartMeta(dev *StorageDevice, meta smartDeviceMeta) {
	if meta.Model != "" && (dev.Model == "" || dev.Model == filepath.Base(dev.DeviceName)) {
		dev.Model = meta.Model
	}
	if meta.SerialNumber != "" && dev.SerialNumber == "" {
		dev.SerialNumber = meta.SerialNumber
	}
	if meta.Interface != "" && (dev.Interface == "" || dev.Interface == "SATA/SCSI") {
		dev.Interface = meta.Interface
	}
	if meta.MediaType != "" && dev.MediaType == "" {
		dev.MediaType = meta.MediaType
	}
	if meta.Capacity > 0 && dev.TotalBytes == 0 {
		dev.TotalBytes = meta.Capacity
	}
}

func readLinuxNVMeIoctlSMART(name, devPath string) (SMARTStatus, bool) {
	// Controller node (e.g. /dev/nvme0 for nvme0n1) is preferred for admin log page commands.
	ctrlPath := devPath
	if ctrl := nvmeControllerName(name); ctrl != name {
		ctrlCandidate := "/dev/" + ctrl
		if _, err := os.Stat(ctrlCandidate); err == nil {
			ctrlPath = ctrlCandidate
		}
	}

	f, err := os.Open(ctrlPath)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return SMARTStatus{
				Supported: true,
				Status:    SMARTStatusUnavailable,
				Source:    "nvme-ioctl",
				Error:     "Requires root privileges for NVMe SMART telemetry",
			}, false
		}
		return SMARTStatus{}, false
	}
	defer f.Close()

	buf := make([]byte, 512)
	cmd := nvmeAdminCmd{
		opcode:    0x02,       // NVMe Admin Get Log Page
		nsid:      0xFFFFFFFF, // Global controller SMART log
		addr:      uint64(uintptr(unsafe.Pointer(&buf[0]))),
		dataLen:   uint32(len(buf)),
		cdw10:     ((uint32(len(buf))/4 - 1) << 16) | 0x02, // LID 0x02 = SMART / Health Info
		timeoutMs: 5000,
	}

	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		f.Fd(),
		uintptr(nvmeIoctlAdminCmd),
		uintptr(unsafe.Pointer(&cmd)),
	)
	runtime.KeepAlive(buf)
	runtime.KeepAlive(&cmd)

	if errno != 0 {
		if errno == syscall.EACCES || errno == syscall.EPERM {
			return SMARTStatus{
				Supported: true,
				Status:    SMARTStatusUnavailable,
				Source:    "nvme-ioctl",
				Error:     "Requires root privileges for NVMe SMART telemetry",
			}, false
		}
		return SMARTStatus{}, false
	}

	return ParseNVMeSMARTLog(buf), true
}

func runLinuxNVMeCLI(devPath string) (SMARTStatus, bool) {
	bin, err := exec.LookPath("nvme")
	if err != nil {
		return SMARTStatus{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), smartCommandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, bin, "smart-log", devPath, "-o", "json").Output()
	if err != nil || len(out) == 0 {
		return SMARTStatus{}, false
	}
	s := ParseNVMeCLIJSON(out)
	return s, s.Available
}

func readLinuxATASGIO(devPath string) (SMARTStatus, bool) {
	f, err := os.Open(devPath)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return SMARTStatus{
				Supported: true,
				Status:    SMARTStatusUnavailable,
				Source:    "sgio",
				Error:     "Requires root privileges for SATA SMART telemetry",
			}, false
		}
		return SMARTStatus{}, false
	}
	defer f.Close()

	// 1. SMART READ DATA (ATA 0xB0 / 0xD0)
	dataBuf, ok := linuxSGIOATAReadSMART(f.Fd(), 0xD0)
	if !ok {
		return SMARTStatus{}, false
	}

	// 2. SMART READ THRESHOLDS (ATA 0xB0 / 0xD1) - optional
	threshBuf, _ := linuxSGIOATAReadSMART(f.Fd(), 0xD1)

	status := ParseATASMARTAttributes(dataBuf, threshBuf, "sgio")

	// 3. SMART RETURN STATUS (ATA 0xB0 / 0xDA)
	if passed, valid := linuxSGIOATAReturnStatus(f.Fd()); valid {
		status.Passed = boolPtr(passed)
		if !passed && status.CriticalWarning == "" {
			status.CriticalWarning = "ATA SMART threshold exceeded"
		}
	}

	status.Evaluate()
	return status, status.Available
}

func linuxSGIOATAReadSMART(fd uintptr, feature uint8) ([]byte, bool) {
	data := make([]byte, 512)
	sense := make([]byte, 32)
	cdb := [16]byte{
		0x85,   // ATA PASS-THROUGH (16)
		4 << 1, // PIO Data-In
		0x0E,   // T_DIR=1, BYT_BLOK=1, T_LENGTH=2 (sector count)
		0x00,
		feature, // 0xD0 = SMART READ DATA, 0xD1 = SMART READ THRESHOLDS
		0x00,
		1, // 1 sector (512 bytes)
		0x00, 0x00, 0x00,
		0x4F, // LBA Mid SMART signature
		0x00,
		0xC2, // LBA High SMART signature
		0x00,
		0xB0, // ATA SMART command
		0x00,
	}

	hdr := sgIOHdr{
		interfaceID:    'S',
		dxferDirection: sgDxferFromDev,
		cmdLen:         uint8(len(cdb)),
		mxSbLen:        uint8(len(sense)),
		dxferLen:       uint32(len(data)),
		dxferp:         uintptr(unsafe.Pointer(&data[0])),
		cmdp:           uintptr(unsafe.Pointer(&cdb[0])),
		sbp:            uintptr(unsafe.Pointer(&sense[0])),
		timeout:        5000,
	}

	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(sgIOIoctl), uintptr(unsafe.Pointer(&hdr)))
	runtime.KeepAlive(data)
	runtime.KeepAlive(sense)
	runtime.KeepAlive(&cdb)
	runtime.KeepAlive(&hdr)

	if errno != 0 || hdr.hostStatus != 0 || (hdr.status != 0 && hdr.status != 0x02) {
		return nil, false
	}
	return data, true
}

func linuxSGIOATAReturnStatus(fd uintptr) (passed bool, ok bool) {
	sense := make([]byte, 32)
	cdb := [16]byte{
		0x85,   // ATA PASS-THROUGH (16)
		3 << 1, // Non-data
		0x20,   // CK_COND=1
		0x00,
		0xDA, // SMART RETURN STATUS
		0x00, 0x00, 0x00, 0x00, 0x00,
		0x4F,
		0x00,
		0xC2,
		0x00,
		0xB0,
		0x00,
	}

	hdr := sgIOHdr{
		interfaceID:    'S',
		dxferDirection: sgDxferNone,
		cmdLen:         uint8(len(cdb)),
		mxSbLen:        uint8(len(sense)),
		sbp:            uintptr(unsafe.Pointer(&sense[0])),
		cmdp:           uintptr(unsafe.Pointer(&cdb[0])),
		timeout:        5000,
	}

	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(sgIOIoctl), uintptr(unsafe.Pointer(&hdr)))
	runtime.KeepAlive(sense)
	runtime.KeepAlive(&cdb)
	runtime.KeepAlive(&hdr)

	if errno != 0 || hdr.hostStatus != 0 || hdr.sbLenWr < 20 {
		return false, false
	}
	// Descriptor format sense data (0x72) with ATA Return Descriptor (0x09) at offset 8.
	if (sense[0]&0x7F) == 0x72 && sense[8] == 0x09 {
		lbaMid := sense[17]
		lbaHigh := sense[19]
		if lbaMid == 0x4F && lbaHigh == 0xC2 {
			return true, true
		}
		if lbaMid == 0xF4 && lbaHigh == 0x2C {
			return false, true
		}
	}
	return false, false
}

func nvmeControllerName(name string) string {
	if !strings.HasPrefix(name, "nvme") {
		return name
	}
	if idx := strings.Index(name[4:], "n"); idx > 0 {
		return name[:4+idx]
	}
	return name
}

func readLinuxSysfsDriveTemp(name, blockDir string) (int, bool) {
	patterns := []string{
		filepath.Join(blockDir, "device", "hwmon", "hwmon*", "temp1_input"),
	}
	if strings.HasPrefix(name, "nvme") {
		ctrl := nvmeControllerName(name)
		patterns = append(patterns,
			filepath.Join("/sys/class/nvme", ctrl, "hwmon*", "temp1_input"),
			filepath.Join("/sys/class/nvme", ctrl, "device", "hwmon", "hwmon*", "temp1_input"),
		)
	}

	for _, pat := range patterns {
		matches, _ := filepath.Glob(pat)
		for _, m := range matches {
			if raw := readTrimmedFile(m); raw != "" {
				if milliC, err := strconv.Atoi(raw); err == nil {
					tempC := milliC / 1000
					if tempC >= -20 && tempC <= 120 {
						return tempC, true
					}
				}
			}
		}
	}
	return 0, false
}

func mapLinuxPartitionFreeSpace() map[string]uint64 {
	freeByDisk := make(map[string]uint64)
	seenMount := make(map[string]bool)
	partitions, _ := disk.Partitions(false)
	for _, p := range partitions {
		if !strings.HasPrefix(p.Device, "/dev/") || seenMount[p.Device] {
			continue
		}
		u, err := disk.Usage(p.Mountpoint)
		if err != nil || u.Total == 0 {
			continue
		}
		seenMount[p.Device] = true
		base := filepath.Base(p.Device)
		parent := linuxPartitionParent(base)
		freeByDisk[parent] += u.Free
	}
	return freeByDisk
}

func linuxPartitionParent(devName string) string {
	if strings.HasPrefix(devName, "nvme") || strings.HasPrefix(devName, "mmcblk") {
		if idx := strings.LastIndex(devName, "p"); idx > 0 {
			if _, err := strconv.Atoi(devName[idx+1:]); err == nil {
				return devName[:idx]
			}
		}
		return devName
	}
	return strings.TrimRight(devName, "0123456789")
}

func collectLinuxFallbackPartitions() []StorageDevice {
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
					Error:  "Mounted volume (no physical block device exposed)",
				},
			})
		}
	}
	return devices
}

func readTrimmedFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
