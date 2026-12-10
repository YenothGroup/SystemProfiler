//go:build windows

package collector

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yusufpapurcu/wmi"
)

type win32DiskDriveSMART struct {
	Model         string
	InterfaceType string
	MediaType     string
	Size          uint64
	DeviceID      string
	Status        string
	SerialNumber  string
	PNPDeviceID   string
	Index         uint32
}

type msftPhysicalDisk struct {
	ObjectId     string
	DeviceId     string
	FriendlyName string
	SerialNumber string
	MediaType    *uint16
	BusType      *uint16
	HealthStatus *uint16
	Size         *uint64
}

type msftStorageReliabilityCounter struct {
	DeviceId               string
	Temperature            *int32
	PowerOnHours           *uint32
	Wear                   *uint32
	ReadErrorsUncorrected  *uint64
	WriteErrorsUncorrected *uint64
	StartStopCycleCount    *uint32
}

type msStorageFailurePredictStatus struct {
	InstanceName   string
	Active         bool
	PredictFailure bool
	Reason         uint32
}

type msStorageFailurePredictData struct {
	InstanceName   string
	VendorSpecific []uint8
}

type msStorageFailurePredictThresholds struct {
	InstanceName   string
	VendorSpecific []uint8
}

func safeWMIQuery(query string, dst interface{}, namespace string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("wmi panic: %v", r)
		}
	}()

	client := &wmi.Client{
		AllowMissingFields: true,
		PtrNil:             true,
		NonePtrZero:        true,
	}
	if namespace == "" {
		return client.Query(query, dst)
	}
	return client.Query(query, dst, nil, namespace)
}

func collectWindowsStorage() []StorageDevice {
	var disks []win32DiskDriveSMART
	if err := safeWMIQuery(
		"SELECT Model, InterfaceType, MediaType, Size, DeviceID, Status, SerialNumber, PNPDeviceID, Index FROM Win32_DiskDrive",
		&disks,
		"",
	); err != nil {
		return nil
	}

	// Query Windows Storage Management API (root\Microsoft\Windows\Storage) for NVMe/SATA/SAS health & reliability.
	physByID := make(map[string]msftPhysicalDisk)
	var physDisks []msftPhysicalDisk
	if err := safeWMIQuery(
		"SELECT ObjectId, DeviceId, FriendlyName, SerialNumber, MediaType, BusType, HealthStatus, Size FROM MSFT_PhysicalDisk",
		&physDisks,
		`root\Microsoft\Windows\Storage`,
	); err == nil {
		for _, pd := range physDisks {
			physByID[strings.TrimSpace(pd.DeviceId)] = pd
		}
	}

	relByID := make(map[string]msftStorageReliabilityCounter)
	var relCounters []msftStorageReliabilityCounter
	if err := safeWMIQuery(
		"SELECT DeviceId, Temperature, PowerOnHours, Wear, ReadErrorsUncorrected, WriteErrorsUncorrected, StartStopCycleCount FROM MSFT_StorageReliabilityCounter",
		&relCounters,
		`root\Microsoft\Windows\Storage`,
	); err == nil {
		for _, rc := range relCounters {
			relByID[strings.TrimSpace(rc.DeviceId)] = rc
		}
	}
	if len(relByID) == 0 && len(physDisks) > 0 {
		for _, pd := range physDisks {
			objID := strings.TrimSpace(pd.ObjectId)
			devID := strings.TrimSpace(pd.DeviceId)
			if objID == "" || devID == "" {
				continue
			}
			var assoc []msftStorageReliabilityCounter
			assocQuery := fmt.Sprintf(
				"ASSOCIATORS OF {MSFT_PhysicalDisk.ObjectId='%s'} WHERE ResultClass=MSFT_StorageReliabilityCounter",
				escapeWMIObjectID(objID),
			)
			if err := safeWMIQuery(assocQuery, &assoc, `root\Microsoft\Windows\Storage`); err == nil && len(assoc) > 0 {
				relByID[devID] = assoc[0]
			}
		}
	}

	// Query legacy/ATA WMI SMART classes in root\WMI (typically requires Administrator privileges).
	var predictStatuses []msStorageFailurePredictStatus
	wmiSmartErr := safeWMIQuery(
		"SELECT InstanceName, Active, PredictFailure, Reason FROM MSStorageDriver_FailurePredictStatus",
		&predictStatuses,
		`root\WMI`,
	)

	var predictData []msStorageFailurePredictData
	var predictThresh []msStorageFailurePredictThresholds
	if wmiSmartErr == nil {
		_ = safeWMIQuery(
			"SELECT InstanceName, VendorSpecific FROM MSStorageDriver_FailurePredictData",
			&predictData,
			`root\WMI`,
		)
		_ = safeWMIQuery(
			"SELECT InstanceName, VendorSpecific FROM MSStorageDriver_FailurePredictThresholds",
			&predictThresh,
			`root\WMI`,
		)
	}

	var devices []StorageDevice
	for _, d := range disks {
		idxKey := strconv.FormatUint(uint64(d.Index), 10)
		model := strings.TrimSpace(d.Model)
		serial := strings.TrimSpace(d.SerialNumber)
		iface := strings.TrimSpace(d.InterfaceType)
		mediaType := normalizeWindowsMediaType(d.MediaType)
		size := d.Size

		// 1. Baseline status from Win32_DiskDrive.Status.
		smart := NormalizeOSSMARTString(d.Status, "wmi-diskdrive")

		// 2. Enrich with MSFT_PhysicalDisk metadata & HealthStatus.
		if pd, ok := physByID[idxKey]; ok {
			if model == "" && strings.TrimSpace(pd.FriendlyName) != "" {
				model = strings.TrimSpace(pd.FriendlyName)
			}
			if serial == "" && strings.TrimSpace(pd.SerialNumber) != "" {
				serial = strings.TrimSpace(pd.SerialNumber)
			}
			if size == 0 && pd.Size != nil {
				size = *pd.Size
			}
			if bus := windowsBusTypeName(pd.BusType); bus != "" {
				iface = bus
			}
			if mt := windowsMSFTMediaType(pd.MediaType, iface); mt != "" {
				mediaType = mt
			}
			if pd.HealthStatus != nil {
				smart = MergeSMARTStatus(smart, windowsHealthStatusToSMART(*pd.HealthStatus))
			}
		}

		// 3. Enrich with MSFT_StorageReliabilityCounter (temperature, wear, power-on hours, errors).
		if rc, ok := relByID[idxKey]; ok {
			relSmart := SMARTStatus{
				Supported: true,
				Source:    "wmi-storage",
			}
			hasMetric := false
			if rc.Temperature != nil && *rc.Temperature > 0 && *rc.Temperature < 120 {
				relSmart.TemperatureC = intPtr(int(*rc.Temperature))
				hasMetric = true
			}
			if rc.PowerOnHours != nil && *rc.PowerOnHours > 0 {
				relSmart.PowerOnHours = uint64Ptr(uint64(*rc.PowerOnHours))
				hasMetric = true
			}
			if rc.Wear != nil && *rc.Wear <= 255 {
				relSmart.WearLevelPercent = intPtr(int(*rc.Wear))
				hasMetric = true
			}
			if rc.StartStopCycleCount != nil && *rc.StartStopCycleCount > 0 {
				relSmart.PowerCycleCount = uint64Ptr(uint64(*rc.StartStopCycleCount))
				hasMetric = true
			}
			var uncorr uint64
			hasUncorr := false
			if rc.ReadErrorsUncorrected != nil {
				uncorr += *rc.ReadErrorsUncorrected
				hasUncorr = true
			}
			if rc.WriteErrorsUncorrected != nil {
				uncorr += *rc.WriteErrorsUncorrected
				hasUncorr = true
			}
			if hasUncorr {
				relSmart.UncorrectableErrs = uint64Ptr(uncorr)
				hasMetric = true
			}
			if hasMetric {
				relSmart.Available = true
				relSmart.Evaluate()
				smart = MergeSMARTStatus(smart, relSmart)
			}
		}

		// 4. Enrich with root\WMI ATA SMART prediction and raw attribute tables.
		if pnp := strings.TrimSpace(d.PNPDeviceID); pnp != "" {
			if st, ok := findMatchingPredictStatus(pnp, predictStatuses); ok {
				predSmart := SMARTStatus{
					Supported: true,
					Available: true,
					Passed:    boolPtr(!st.PredictFailure),
					Source:    "wmi-smart",
				}
				if st.PredictFailure {
					predSmart.Status = SMARTStatusFailed
					predSmart.CriticalWarning = fmt.Sprintf("SMART failure predicted (code %d)", st.Reason)
				}
				predSmart.Evaluate()
				smart = MergeSMARTStatus(smart, predSmart)
			}
			if dataEntry, ok := findMatchingPredictData(pnp, predictData); ok && len(dataEntry.VendorSpecific) >= 362 {
				var threshBytes []byte
				if th, ok := findMatchingPredictThresh(pnp, predictThresh); ok {
					threshBytes = th.VendorSpecific
				}
				ataSmart := ParseATASMARTAttributes(dataEntry.VendorSpecific, threshBytes, "wmi-smart")
				if ataSmart.Available {
					smart = MergeSMARTStatus(smart, ataSmart)
				}
			}
		}

		// 5. Optional smartctl enrichment if smartmontools is installed on PATH.
		if scStatus, meta, ran := RunSmartctl(fmt.Sprintf("/dev/pd%d", d.Index)); ran {
			if scStatus.Available {
				smart = MergeSMARTStatus(smart, scStatus)
			}
			if model == "" && meta.Model != "" {
				model = meta.Model
			}
			if serial == "" && meta.SerialNumber != "" {
				serial = meta.SerialNumber
			}
			if iface == "" && meta.Interface != "" {
				iface = meta.Interface
			}
			if mediaType == "" && meta.MediaType != "" {
				mediaType = meta.MediaType
			}
		}

		if iface == "" {
			iface = "Fixed Disk"
		}

		// Note when only basic OS health is available without elevated SMART telemetry.
		if smart.Available &&
			smart.TemperatureC == nil &&
			smart.HealthPercent == nil &&
			smart.PowerOnHours == nil &&
			smart.ReallocatedSectors == nil &&
			wmiSmartErr != nil &&
			smart.Error == "" {
			smart.Error = "Basic OS health only (run as Administrator for full SMART telemetry)"
		}

		smart.Evaluate()
		devices = append(devices, StorageDevice{
			DeviceName:   d.DeviceID,
			Model:        model,
			SerialNumber: serial,
			Interface:    iface,
			MediaType:    mediaType,
			TotalBytes:   size,
			SMART:        smart,
		})
	}

	return devices
}

func windowsBusTypeName(bus *uint16) string {
	if bus == nil {
		return ""
	}
	switch *bus {
	case 1:
		return "SCSI"
	case 3:
		return "ATA"
	case 7:
		return "USB"
	case 8:
		return "RAID"
	case 10:
		return "SAS"
	case 11:
		return "SATA"
	case 12:
		return "SD"
	case 13:
		return "MMC"
	case 17:
		return "NVMe"
	default:
		return ""
	}
}

func windowsMSFTMediaType(mt *uint16, iface string) string {
	if mt == nil {
		return ""
	}
	switch *mt {
	case 3:
		return "HDD"
	case 4:
		if iface == "NVMe" {
			return "NVMe SSD"
		}
		return "SSD"
	case 5:
		return "SCM"
	default:
		return ""
	}
}

func normalizeWindowsMediaType(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "removable"):
		return "Removable"
	case strings.Contains(lower, "external"):
		return "External"
	default:
		return ""
	}
}

func windowsHealthStatusToSMART(health uint16) SMARTStatus {
	s := SMARTStatus{
		Supported: true,
		Available: true,
		Source:    "wmi-storage",
	}
	switch health {
	case 0: // Healthy
		s.Passed = boolPtr(true)
		s.Status = SMARTStatusHealthy
	case 1: // Warning
		s.Status = SMARTStatusWarning
		s.CriticalWarning = "Windows Storage HealthStatus: Warning"
	case 2: // Unhealthy
		s.Passed = boolPtr(false)
		s.Status = SMARTStatusFailed
		s.CriticalWarning = "Windows Storage HealthStatus: Unhealthy"
	default:
		s.Available = false
		s.Status = SMARTStatusUnavailable
	}
	s.Evaluate()
	return s
}

func wmiInstanceMatchesPNP(instanceName, pnpDeviceID string) bool {
	inst := strings.ToLower(strings.TrimSpace(instanceName))
	pnp := strings.ToLower(strings.TrimSpace(pnpDeviceID))
	if inst == "" || pnp == "" {
		return false
	}
	return strings.HasPrefix(inst, pnp) || strings.Contains(inst, pnp)
}

func findMatchingPredictStatus(pnp string, items []msStorageFailurePredictStatus) (msStorageFailurePredictStatus, bool) {
	for _, it := range items {
		if wmiInstanceMatchesPNP(it.InstanceName, pnp) {
			return it, true
		}
	}
	return msStorageFailurePredictStatus{}, false
}

func findMatchingPredictData(pnp string, items []msStorageFailurePredictData) (msStorageFailurePredictData, bool) {
	for _, it := range items {
		if wmiInstanceMatchesPNP(it.InstanceName, pnp) {
			return it, true
		}
	}
	return msStorageFailurePredictData{}, false
}

func findMatchingPredictThresh(pnp string, items []msStorageFailurePredictThresholds) (msStorageFailurePredictThresholds, bool) {
	for _, it := range items {
		if wmiInstanceMatchesPNP(it.InstanceName, pnp) {
			return it, true
		}
	}
	return msStorageFailurePredictThresholds{}, false
}

func escapeWMIObjectID(id string) string {
	id = strings.ReplaceAll(id, `\`, `\\`)
	id = strings.ReplaceAll(id, `'`, `\'`)
	return id
}
