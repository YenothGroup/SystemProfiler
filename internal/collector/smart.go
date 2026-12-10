package collector

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const smartCommandTimeout = 5 * time.Second

type smartDeviceMeta struct {
	Model        string
	SerialNumber string
	Interface    string
	MediaType    string
	Capacity     uint64
}

func boolPtr(v bool) *bool       { return &v }
func intPtr(v int) *int          { return &v }
func uint64Ptr(v uint64) *uint64 { return &v }

// FormatDisplayName returns a clean drive label combining model and interface/media metadata.
func (d StorageDevice) FormatDisplayName() string {
	model := strings.TrimSpace(d.Model)
	if model == "" {
		model = d.DeviceName
	}
	if model == "" {
		model = "Unknown Storage Drive"
	}

	var tags []string
	if d.Interface != "" && !strings.Contains(strings.ToLower(model), strings.ToLower(d.Interface)) {
		tags = append(tags, d.Interface)
	}
	if d.MediaType != "" &&
		!strings.Contains(strings.ToLower(model), strings.ToLower(d.MediaType)) &&
		!strings.EqualFold(d.MediaType, d.Interface) {
		tags = append(tags, d.MediaType)
	}
	if len(tags) > 0 {
		return fmt.Sprintf("%s [%s]", model, strings.Join(tags, " / "))
	}
	return model
}

// Evaluate computes derived health metrics and normalizes SMARTStatus.Status.
func (s *SMARTStatus) Evaluate() {
	// Derive HealthPercent <-> WearLevelPercent if only one is populated.
	if s.HealthPercent == nil && s.WearLevelPercent != nil {
		rem := 100 - *s.WearLevelPercent
		if rem < 0 {
			rem = 0
		}
		if rem > 100 {
			rem = 100
		}
		s.HealthPercent = intPtr(rem)
	} else if s.WearLevelPercent == nil && s.HealthPercent != nil {
		wear := 100 - *s.HealthPercent
		if wear < 0 {
			wear = 0
		}
		s.WearLevelPercent = intPtr(wear)
	}

	// If explicit failure predicted or status already Failed.
	if (s.Passed != nil && !*s.Passed) || strings.EqualFold(s.Status, SMARTStatusFailed) {
		s.Supported = true
		s.Available = true
		s.Status = SMARTStatusFailed
		return
	}

	// Collect warning conditions from telemetry.
	var warnings []string
	if s.ReallocatedSectors != nil && *s.ReallocatedSectors > 0 {
		warnings = append(warnings, fmt.Sprintf("Reallocated sectors: %d", *s.ReallocatedSectors))
	}
	if s.PendingSectors != nil && *s.PendingSectors > 0 {
		warnings = append(warnings, fmt.Sprintf("Pending sectors: %d", *s.PendingSectors))
	}
	if s.UncorrectableErrs != nil && *s.UncorrectableErrs > 0 {
		warnings = append(warnings, fmt.Sprintf("Uncorrectable errors: %d", *s.UncorrectableErrs))
	}
	if s.HealthPercent != nil && *s.HealthPercent <= 10 {
		warnings = append(warnings, fmt.Sprintf("Low remaining drive life (%d%%)", *s.HealthPercent))
	}
	if s.TemperatureC != nil && *s.TemperatureC >= 60 {
		warnings = append(warnings, fmt.Sprintf("High temperature (%d°C)", *s.TemperatureC))
	}

	if s.CriticalWarning != "" || len(warnings) > 0 || strings.EqualFold(s.Status, SMARTStatusWarning) {
		if s.CriticalWarning == "" && len(warnings) > 0 {
			s.CriticalWarning = strings.Join(warnings, "; ")
		}
		s.Supported = true
		s.Available = true
		s.Status = SMARTStatusWarning
		return
	}

	if s.Available || (s.Passed != nil && *s.Passed) {
		s.Supported = true
		s.Available = true
		s.Status = SMARTStatusHealthy
		return
	}

	if strings.EqualFold(s.Status, SMARTStatusUnsupported) || (!s.Supported && s.Status != SMARTStatusUnavailable && s.Error == "") {
		if s.Status == "" {
			s.Status = SMARTStatusUnavailable
		}
		return
	}

	if !s.Supported && s.Status == SMARTStatusUnsupported {
		return
	}

	if s.Status == "" {
		s.Status = SMARTStatusUnavailable
	}
}

// FormatMetrics returns a compact bullet-separated string of available SMART metrics.
func (s SMARTStatus) FormatMetrics() string {
	var parts []string
	if s.TemperatureC != nil {
		parts = append(parts, fmt.Sprintf("%d°C", *s.TemperatureC))
	}
	if s.HealthPercent != nil {
		parts = append(parts, fmt.Sprintf("%d%% Life", *s.HealthPercent))
	}
	if s.PowerOnHours != nil {
		parts = append(parts, fmt.Sprintf("%d hrs", *s.PowerOnHours))
	}
	if s.PowerCycleCount != nil && *s.PowerCycleCount > 0 && len(parts) < 3 {
		parts = append(parts, fmt.Sprintf("%d cycles", *s.PowerCycleCount))
	}
	if s.ReallocatedSectors != nil && *s.ReallocatedSectors > 0 {
		parts = append(parts, fmt.Sprintf("Reallocated: %d", *s.ReallocatedSectors))
	}
	if s.PendingSectors != nil && *s.PendingSectors > 0 {
		parts = append(parts, fmt.Sprintf("Pending: %d", *s.PendingSectors))
	}
	if s.UncorrectableErrs != nil && *s.UncorrectableErrs > 0 {
		parts = append(parts, fmt.Sprintf("Media/Uncorr Errs: %d", *s.UncorrectableErrs))
	}
	if s.CriticalWarning != "" {
		parts = append(parts, s.CriticalWarning)
	}
	if len(parts) == 0 && s.Error != "" {
		return s.Error
	}
	return strings.Join(parts, " • ")
}

// FormatSummary builds a single-line human-readable SMART health summary.
func (s SMARTStatus) FormatSummary() string {
	status := s.Status
	if status == "" {
		status = SMARTStatusUnavailable
	}
	metrics := s.FormatMetrics()
	if metrics == "" {
		return status
	}
	if status == SMARTStatusUnavailable || status == SMARTStatusUnsupported {
		return fmt.Sprintf("%s (%s)", status, metrics)
	}
	return fmt.Sprintf("%s • %s", status, metrics)
}

// MergeSMARTStatus merges non-empty telemetry from extra into base, keeping more severe health states.
func MergeSMARTStatus(base, extra SMARTStatus) SMARTStatus {
	out := base
	if extra.Supported {
		out.Supported = true
	}
	if extra.Available {
		out.Available = true
	}
	if extra.Passed != nil {
		if out.Passed == nil || !*extra.Passed {
			out.Passed = boolPtr(*extra.Passed)
		}
	}
	if out.HealthPercent == nil && extra.HealthPercent != nil {
		out.HealthPercent = intPtr(*extra.HealthPercent)
	}
	if out.WearLevelPercent == nil && extra.WearLevelPercent != nil {
		out.WearLevelPercent = intPtr(*extra.WearLevelPercent)
	}
	if out.TemperatureC == nil && extra.TemperatureC != nil {
		out.TemperatureC = intPtr(*extra.TemperatureC)
	}
	if out.PowerOnHours == nil && extra.PowerOnHours != nil {
		out.PowerOnHours = uint64Ptr(*extra.PowerOnHours)
	}
	if out.PowerCycleCount == nil && extra.PowerCycleCount != nil {
		out.PowerCycleCount = uint64Ptr(*extra.PowerCycleCount)
	}
	if out.ReallocatedSectors == nil && extra.ReallocatedSectors != nil {
		out.ReallocatedSectors = uint64Ptr(*extra.ReallocatedSectors)
	}
	if out.PendingSectors == nil && extra.PendingSectors != nil {
		out.PendingSectors = uint64Ptr(*extra.PendingSectors)
	}
	if out.UncorrectableErrs == nil && extra.UncorrectableErrs != nil {
		out.UncorrectableErrs = uint64Ptr(*extra.UncorrectableErrs)
	}
	if extra.CriticalWarning != "" {
		if out.CriticalWarning == "" {
			out.CriticalWarning = extra.CriticalWarning
		} else if !strings.Contains(out.CriticalWarning, extra.CriticalWarning) {
			out.CriticalWarning += "; " + extra.CriticalWarning
		}
	}
	if extra.Source != "" {
		if out.Source == "" {
			out.Source = extra.Source
		} else if !strings.Contains(out.Source, extra.Source) {
			out.Source += "+" + extra.Source
		}
	}

	// Preserve more severe explicit status.
	if smartSeverity(extra.Status) > smartSeverity(out.Status) {
		out.Status = extra.Status
	}

	// Clear error note once telemetry is available, otherwise keep the most informative error.
	if out.Available {
		if extra.Error != "" && out.Error == "" && out.TemperatureC == nil && out.HealthPercent == nil && out.PowerOnHours == nil {
			out.Error = extra.Error
		} else if out.TemperatureC != nil || out.HealthPercent != nil || out.PowerOnHours != nil {
			out.Error = ""
		}
	} else if out.Error == "" && extra.Error != "" {
		out.Error = extra.Error
	}

	out.Evaluate()
	return out
}

func smartSeverity(status string) int {
	switch status {
	case SMARTStatusFailed:
		return 5
	case SMARTStatusWarning:
		return 4
	case SMARTStatusHealthy:
		return 3
	case SMARTStatusUnsupported:
		return 2
	case SMARTStatusUnavailable:
		return 1
	default:
		return 0
	}
}

// NormalizeOSSMARTString converts OS-reported SMART status strings (e.g., Windows WMI or macOS diskutil)
// into a baseline SMARTStatus.
func NormalizeOSSMARTString(raw, source string) SMARTStatus {
	s := SMARTStatus{Source: source}
	v := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case v == "" || v == "unknown" || v == "unavailable":
		s.Status = SMARTStatusUnavailable
	case v == "not supported" || v == "unsupported" || strings.Contains(v, "not supported"):
		s.Supported = false
		s.Available = false
		s.Status = SMARTStatusUnsupported
	case v == "ok" || v == "verified" || v == "healthy" || v == "passed":
		s.Supported = true
		s.Available = true
		s.Passed = boolPtr(true)
		s.Status = SMARTStatusHealthy
	case strings.Contains(v, "degraded") || strings.Contains(v, "warning") || strings.Contains(v, "stressed"):
		s.Supported = true
		s.Available = true
		s.Status = SMARTStatusWarning
		s.CriticalWarning = fmt.Sprintf("OS reported status: %s", strings.TrimSpace(raw))
	case strings.Contains(v, "fail") || strings.Contains(v, "pred") || strings.Contains(v, "error") || strings.Contains(v, "unhealthy"):
		s.Supported = true
		s.Available = true
		s.Passed = boolPtr(false)
		s.Status = SMARTStatusFailed
		s.CriticalWarning = fmt.Sprintf("OS reported status: %s", strings.TrimSpace(raw))
	default:
		s.Status = SMARTStatusUnavailable
	}
	s.Evaluate()
	return s
}

func formatNVMeCriticalWarning(mask uint8) string {
	if mask == 0 {
		return ""
	}
	var reasons []string
	if mask&0x01 != 0 {
		reasons = append(reasons, "Available spare below threshold")
	}
	if mask&0x02 != 0 {
		reasons = append(reasons, "Temperature threshold exceeded")
	}
	if mask&0x04 != 0 {
		reasons = append(reasons, "NVM subsystem reliability degraded")
	}
	if mask&0x08 != 0 {
		reasons = append(reasons, "Media in read-only mode")
	}
	if mask&0x10 != 0 {
		reasons = append(reasons, "Volatile memory backup failed")
	}
	if len(reasons) == 0 {
		return fmt.Sprintf("NVMe critical warning (0x%02x)", mask)
	}
	return strings.Join(reasons, "; ")
}

// ParseNVMeSMARTLog parses a raw 512-byte NVMe SMART / Health Information Log Page (LID 0x02).
func ParseNVMeSMARTLog(buf []byte) SMARTStatus {
	if len(buf) < 176 {
		return SMARTStatus{
			Status: SMARTStatusUnavailable,
			Source: "nvme-ioctl",
			Error:  "NVMe SMART log buffer too short",
		}
	}

	status := SMARTStatus{
		Supported: true,
		Available: true,
		Source:    "nvme-ioctl",
	}

	critWarn := buf[0]
	if critWarn != 0 {
		status.Passed = boolPtr(false)
		status.CriticalWarning = formatNVMeCriticalWarning(critWarn)
	} else {
		status.Passed = boolPtr(true)
	}

	tempK := binary.LittleEndian.Uint16(buf[1:3])
	if tempK >= 200 && tempK <= 450 {
		status.TemperatureC = intPtr(int(tempK) - 273)
	}

	pctUsed := int(buf[5])
	status.WearLevelPercent = intPtr(pctUsed)
	rem := 100 - pctUsed
	if rem < 0 {
		rem = 0
	}
	status.HealthPercent = intPtr(rem)

	powerCycles := binary.LittleEndian.Uint64(buf[112:120])
	powerOnHours := binary.LittleEndian.Uint64(buf[128:136])
	mediaErrors := binary.LittleEndian.Uint64(buf[160:168])

	status.PowerCycleCount = uint64Ptr(powerCycles)
	status.PowerOnHours = uint64Ptr(powerOnHours)
	status.UncorrectableErrs = uint64Ptr(mediaErrors)

	status.Evaluate()
	return status
}

// ParseATASMARTAttributes parses raw 512-byte ATA SMART READ DATA and optional 512-byte READ THRESHOLDS.
// Used by both Linux SG_IO passthrough and Windows WMI MSStorageDriver_FailurePredictData.
func ParseATASMARTAttributes(data, thresholds []byte, source string) SMARTStatus {
	if len(data) < 362 {
		return SMARTStatus{
			Status: SMARTStatusUnavailable,
			Source: source,
			Error:  "ATA SMART attribute buffer too short",
		}
	}

	threshMap := make(map[uint8]uint8)
	if len(thresholds) >= 362 {
		for i := 0; i < 30; i++ {
			off := 2 + i*12
			id := thresholds[off]
			if id == 0 {
				continue
			}
			threshMap[id] = thresholds[off+1]
		}
	}

	status := SMARTStatus{
		Supported: true,
		Available: true,
		Source:    source,
	}

	var parsedAny bool
	var temp194, temp190 *int
	var healthCandidate *int
	var breached []string

	for i := 0; i < 30; i++ {
		off := 2 + i*12
		id := data[off]
		if id == 0 {
			continue
		}
		parsedAny = true
		flags := binary.LittleEndian.Uint16(data[off+1 : off+3])
		current := data[off+3]

		// 48-bit little-endian raw value (bytes 5..10).
		var rawBuf [8]byte
		copy(rawBuf[:6], data[off+5:off+11])
		rawVal := binary.LittleEndian.Uint64(rawBuf[:])

		if thresh, ok := threshMap[id]; ok && thresh > 0 && current > 0 && current <= thresh {
			if flags&0x01 != 0 {
				// Pre-fail attribute at or below threshold.
				status.Passed = boolPtr(false)
			}
			breached = append(breached, fmt.Sprintf("SMART attribute %d below threshold (%d <= %d)", id, current, thresh))
		}

		switch id {
		case 5: // Reallocated_Sector_Ct
			v := rawVal & 0xFFFFFFFF
			status.ReallocatedSectors = uint64Ptr(v)
		case 9: // Power_On_Hours
			hours := rawVal
			if hours > 1_000_000 {
				// Some drives pack minutes/seconds in upper bytes.
				hours = rawVal & 0xFFFFFF
			}
			status.PowerOnHours = uint64Ptr(hours)
		case 12: // Power_Cycle_Count
			status.PowerCycleCount = uint64Ptr(rawVal & 0xFFFFFFFF)
		case 177, 202, 231, 233: // Wear / SSD Life Remaining
			if current >= 1 && current <= 100 && healthCandidate == nil {
				healthCandidate = intPtr(int(current))
			}
		case 190: // Airflow_Temperature_Cel
			t := int(int8(data[off+5]))
			if t >= -20 && t <= 110 {
				temp190 = intPtr(t)
			}
		case 194: // Temperature_Celsius
			t := int(int8(data[off+5]))
			if t >= -20 && t <= 110 {
				temp194 = intPtr(t)
			}
		case 197: // Current_Pending_Sector
			v := rawVal & 0xFFFFFFFF
			status.PendingSectors = uint64Ptr(v)
		case 198: // Offline_Uncorrectable
			v := rawVal & 0xFFFFFFFF
			status.UncorrectableErrs = uint64Ptr(v)
		}
	}

	if !parsedAny {
		return SMARTStatus{
			Status: SMARTStatusUnavailable,
			Source: source,
			Error:  "No valid ATA SMART attributes found",
		}
	}

	if temp194 != nil {
		status.TemperatureC = temp194
	} else if temp190 != nil {
		status.TemperatureC = temp190
	}
	if healthCandidate != nil {
		status.HealthPercent = healthCandidate
	}
	if len(breached) > 0 {
		status.CriticalWarning = strings.Join(breached, "; ")
	}
	if status.Passed == nil {
		status.Passed = boolPtr(true)
	}

	status.Evaluate()
	return status
}

// RunSmartctl invokes smartctl in JSON mode if available on PATH.
// Note: smartctl uses a bitmask exit code where non-zero values (such as bit 3 = 8)
// indicate a failing drive rather than a command invocation failure, so stdout is
// always parsed when present.
func RunSmartctl(devicePath string) (SMARTStatus, smartDeviceMeta, bool) {
	bin, err := exec.LookPath("smartctl")
	if err != nil {
		return SMARTStatus{}, smartDeviceMeta{}, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), smartCommandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "--json=c", "-i", "-H", "-A", devicePath)
	out, runErr := cmd.Output()
	if len(out) == 0 {
		if runErr != nil {
			return SMARTStatus{
				Status: SMARTStatusUnavailable,
				Source: "smartctl",
				Error:  "smartctl failed to read device",
			}, smartDeviceMeta{}, true
		}
		return SMARTStatus{}, smartDeviceMeta{}, false
	}

	status, meta := ParseSmartctlJSON(out)
	return status, meta, true
}

// ParseSmartctlJSON decodes `smartctl --json=c -i -H -A` output for NVMe, ATA/SATA, and SCSI drives.
func ParseSmartctlJSON(raw []byte) (SMARTStatus, smartDeviceMeta) {
	var payload struct {
		Smartctl struct {
			ExitStatus int `json:"exit_status"`
			Messages   []struct {
				String   string `json:"string"`
				Severity string `json:"severity"`
			} `json:"messages"`
		} `json:"smartctl"`
		Device struct {
			Protocol string `json:"protocol"`
			Type     string `json:"type"`
		} `json:"device"`
		ModelName    string `json:"model_name"`
		SerialNumber string `json:"serial_number"`
		UserCapacity struct {
			Bytes uint64 `json:"bytes"`
		} `json:"user_capacity"`
		RotationRate *int `json:"rotation_rate"`
		SmartSupport struct {
			Available bool `json:"available"`
			Enabled   bool `json:"enabled"`
		} `json:"smart_support"`
		SmartStatus *struct {
			Passed *bool `json:"passed"`
		} `json:"smart_status"`
		Temperature *struct {
			Current *int `json:"current"`
		} `json:"temperature"`
		PowerOnTime *struct {
			Hours *uint64 `json:"hours"`
		} `json:"power_on_time"`
		PowerCycleCount *uint64 `json:"power_cycle_count"`

		NVMeLog *struct {
			CriticalWarning         uint8   `json:"critical_warning"`
			Temperature             *int    `json:"temperature"`
			AvailableSpare          *int    `json:"available_spare"`
			AvailableSpareThreshold *int    `json:"available_spare_threshold"`
			PercentageUsed          *int    `json:"percentage_used"`
			PowerCycles             *uint64 `json:"power_cycles"`
			PowerOnHours            *uint64 `json:"power_on_hours"`
			MediaErrors             *uint64 `json:"media_errors"`
		} `json:"nvme_smart_health_information_log"`

		ATAAttributes *struct {
			Table []struct {
				ID         int    `json:"id"`
				Name       string `json:"name"`
				Value      int    `json:"value"`
				Worst      int    `json:"worst"`
				Thresh     int    `json:"thresh"`
				WhenFailed string `json:"when_failed"`
				Raw        struct {
					Value  uint64 `json:"value"`
					String string `json:"string"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`

		SCSIGrownDefectList *uint64 `json:"scsi_grown_defect_list"`
		SCSIPercentageUsed  *int    `json:"scsi_percentage_used_endurance_indicator"`
	}

	status := SMARTStatus{
		Source: "smartctl",
		Status: SMARTStatusUnavailable,
	}
	var meta smartDeviceMeta

	if err := json.Unmarshal(raw, &payload); err != nil {
		status.Error = "Failed to parse smartctl JSON output"
		return status, meta
	}

	meta.Model = strings.TrimSpace(payload.ModelName)
	meta.SerialNumber = strings.TrimSpace(payload.SerialNumber)
	meta.Capacity = payload.UserCapacity.Bytes
	switch strings.ToUpper(strings.TrimSpace(payload.Device.Protocol)) {
	case "NVME":
		meta.Interface = "NVMe"
		meta.MediaType = "NVMe SSD"
	case "ATA":
		meta.Interface = "SATA"
	case "SCSI":
		meta.Interface = "SCSI/SAS"
	}
	if payload.RotationRate != nil {
		if *payload.RotationRate == 0 && meta.MediaType == "" {
			meta.MediaType = "SSD"
		} else if *payload.RotationRate > 0 {
			meta.MediaType = "HDD"
		}
	}

	// Inspect diagnostic messages for permission or unsupported hints.
	var msgTexts []string
	var permDenied, unsupported bool
	for _, m := range payload.Smartctl.Messages {
		s := strings.TrimSpace(m.String)
		if s == "" {
			continue
		}
		msgTexts = append(msgTexts, s)
		lower := strings.ToLower(s)
		if strings.Contains(lower, "permission denied") ||
			strings.Contains(lower, "operation not permitted") ||
			strings.Contains(lower, "access is denied") ||
			strings.Contains(lower, "requires administrator") {
			permDenied = true
		}
		if strings.Contains(lower, "does not support smart") ||
			strings.Contains(lower, "smart support is: unavailable") ||
			strings.Contains(lower, "unknown usb bridge") ||
			strings.Contains(lower, "unable to detect device type") {
			unsupported = true
		}
	}

	if payload.SmartSupport.Available || payload.SmartStatus != nil || payload.NVMeLog != nil || payload.ATAAttributes != nil {
		status.Supported = true
	}

	if payload.SmartStatus != nil && payload.SmartStatus.Passed != nil {
		status.Available = true
		status.Passed = boolPtr(*payload.SmartStatus.Passed)
	}

	// Bit 3 (8) in smartctl exit status means SMART status returned DISK FAILING.
	if payload.Smartctl.ExitStatus&8 != 0 {
		status.Supported = true
		status.Available = true
		status.Passed = boolPtr(false)
	}

	if payload.Temperature != nil && payload.Temperature.Current != nil {
		status.Available = true
		status.TemperatureC = intPtr(*payload.Temperature.Current)
	}
	if payload.PowerOnTime != nil && payload.PowerOnTime.Hours != nil {
		status.Available = true
		status.PowerOnHours = uint64Ptr(*payload.PowerOnTime.Hours)
	}
	if payload.PowerCycleCount != nil {
		status.Available = true
		status.PowerCycleCount = uint64Ptr(*payload.PowerCycleCount)
	}

	// NVMe health log
	if payload.NVMeLog != nil {
		status.Supported = true
		status.Available = true
		if payload.NVMeLog.CriticalWarning != 0 {
			status.Passed = boolPtr(false)
			status.CriticalWarning = formatNVMeCriticalWarning(payload.NVMeLog.CriticalWarning)
		}
		if status.TemperatureC == nil && payload.NVMeLog.Temperature != nil {
			status.TemperatureC = intPtr(*payload.NVMeLog.Temperature)
		}
		if payload.NVMeLog.PercentageUsed != nil {
			status.WearLevelPercent = intPtr(*payload.NVMeLog.PercentageUsed)
		}
		if status.PowerOnHours == nil && payload.NVMeLog.PowerOnHours != nil {
			status.PowerOnHours = uint64Ptr(*payload.NVMeLog.PowerOnHours)
		}
		if status.PowerCycleCount == nil && payload.NVMeLog.PowerCycles != nil {
			status.PowerCycleCount = uint64Ptr(*payload.NVMeLog.PowerCycles)
		}
		if payload.NVMeLog.MediaErrors != nil {
			status.UncorrectableErrs = uint64Ptr(*payload.NVMeLog.MediaErrors)
		}
	}

	// ATA/SATA SMART attributes
	if payload.ATAAttributes != nil && len(payload.ATAAttributes.Table) > 0 {
		status.Supported = true
		status.Available = true
		var failedAttrs []string
		for _, attr := range payload.ATAAttributes.Table {
			if attr.WhenFailed != "" && !strings.EqualFold(attr.WhenFailed, "-") {
				if strings.EqualFold(attr.WhenFailed, "now") {
					status.Passed = boolPtr(false)
				}
				failedAttrs = append(failedAttrs, fmt.Sprintf("%s (%s)", attr.Name, attr.WhenFailed))
			}

			switch attr.ID {
			case 5:
				status.ReallocatedSectors = uint64Ptr(attr.Raw.Value & 0xFFFFFFFF)
			case 9:
				if status.PowerOnHours == nil {
					hours := attr.Raw.Value
					if hours > 1_000_000 {
						hours = attr.Raw.Value & 0xFFFFFF
					}
					status.PowerOnHours = uint64Ptr(hours)
				}
			case 12:
				if status.PowerCycleCount == nil {
					status.PowerCycleCount = uint64Ptr(attr.Raw.Value & 0xFFFFFFFF)
				}
			case 177, 202, 231, 233:
				if status.HealthPercent == nil && attr.Value >= 1 && attr.Value <= 100 {
					status.HealthPercent = intPtr(attr.Value)
				}
			case 194, 190:
				if status.TemperatureC == nil {
					t := int(int8(attr.Raw.Value & 0xFF))
					if t >= -20 && t <= 110 {
						status.TemperatureC = intPtr(t)
					}
				}
			case 197:
				status.PendingSectors = uint64Ptr(attr.Raw.Value & 0xFFFFFFFF)
			case 198:
				status.UncorrectableErrs = uint64Ptr(attr.Raw.Value & 0xFFFFFFFF)
			}
		}
		if len(failedAttrs) > 0 && status.CriticalWarning == "" {
			status.CriticalWarning = "Failed attributes: " + strings.Join(failedAttrs, ", ")
		}
	}

	// SCSI/SAS telemetry
	if payload.SCSIGrownDefectList != nil {
		status.Supported = true
		status.Available = true
		status.ReallocatedSectors = uint64Ptr(*payload.SCSIGrownDefectList)
	}
	if payload.SCSIPercentageUsed != nil {
		status.Supported = true
		status.Available = true
		status.WearLevelPercent = intPtr(*payload.SCSIPercentageUsed)
	}

	if !status.Available {
		switch {
		case permDenied:
			status.Supported = true
			status.Status = SMARTStatusUnavailable
			status.Error = "Requires elevated privileges (root/Administrator)"
		case unsupported || (!payload.SmartSupport.Available && payload.Smartctl.ExitStatus != 0):
			status.Supported = false
			status.Status = SMARTStatusUnsupported
			if len(msgTexts) > 0 {
				status.Error = msgTexts[0]
			}
		default:
			status.Status = SMARTStatusUnavailable
			if len(msgTexts) > 0 {
				status.Error = msgTexts[0]
			}
		}
	}

	status.Evaluate()
	return status, meta
}

// ParseNVMeCLIJSON decodes `nvme smart-log <dev> -o json` output.
func ParseNVMeCLIJSON(raw []byte) SMARTStatus {
	var payload struct {
		CriticalWarning *uint8  `json:"critical_warning"`
		Temperature     *int    `json:"temperature"`
		PercentUsed     *int    `json:"percent_used"`
		PowerCycles     *uint64 `json:"power_cycles"`
		PowerOnHours    *uint64 `json:"power_on_hours"`
		MediaErrors     *uint64 `json:"media_errors"`
	}

	status := SMARTStatus{
		Source: "nvme-cli",
		Status: SMARTStatusUnavailable,
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		status.Error = "Failed to parse nvme smart-log JSON"
		return status
	}

	if payload.CriticalWarning == nil && payload.Temperature == nil && payload.PercentUsed == nil {
		return status
	}

	status.Supported = true
	status.Available = true

	if payload.CriticalWarning != nil {
		if *payload.CriticalWarning != 0 {
			status.Passed = boolPtr(false)
			status.CriticalWarning = formatNVMeCriticalWarning(*payload.CriticalWarning)
		} else {
			status.Passed = boolPtr(true)
		}
	}
	if payload.Temperature != nil {
		t := *payload.Temperature
		// nvme-cli reports Kelvin (e.g. 310) in older versions and Celsius in some versions.
		if t > 200 {
			t -= 273
		}
		if t >= -20 && t <= 120 {
			status.TemperatureC = intPtr(t)
		}
	}
	if payload.PercentUsed != nil {
		status.WearLevelPercent = intPtr(*payload.PercentUsed)
	}
	if payload.PowerCycles != nil {
		status.PowerCycleCount = uint64Ptr(*payload.PowerCycles)
	}
	if payload.PowerOnHours != nil {
		status.PowerOnHours = uint64Ptr(*payload.PowerOnHours)
	}
	if payload.MediaErrors != nil {
		status.UncorrectableErrs = uint64Ptr(*payload.MediaErrors)
	}

	status.Evaluate()
	return status
}

// ParseDiskutilInfo parses key fields from macOS `diskutil info /dev/diskX` text output.
func ParseDiskutilInfo(output string) (SMARTStatus, smartDeviceMeta) {
	var meta smartDeviceMeta
	var smartRaw string
	for _, line := range strings.Split(output, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		switch key {
		case "Device / Media Name":
			meta.Model = val
		case "Protocol":
			meta.Interface = normalizeDarwinProtocol(val)
		case "Solid State":
			if strings.EqualFold(val, "Yes") {
				meta.MediaType = "SSD"
			} else if strings.EqualFold(val, "No") {
				meta.MediaType = "HDD"
			}
		case "Disk Size":
			// Example: "500.3 GB (500277792768 Bytes) (exactly 977105064 512-Byte-Units)"
			if start := strings.Index(val, "("); start != -1 {
				rest := val[start+1:]
				if fields := strings.Fields(rest); len(fields) >= 2 && strings.HasPrefix(strings.ToLower(fields[1]), "byte") {
					if bytesVal, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
						meta.Capacity = bytesVal
					}
				}
			}
		case "SMART Status":
			smartRaw = val
		}
	}

	if meta.Interface == "NVMe" && meta.MediaType == "SSD" {
		meta.MediaType = "NVMe SSD"
	}

	status := NormalizeOSSMARTString(smartRaw, "diskutil")
	return status, meta
}

func normalizeDarwinProtocol(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "apple fabric") || strings.Contains(lower, "pci-express") || strings.Contains(lower, "nvme"):
		return "NVMe"
	case strings.Contains(lower, "sata"):
		return "SATA"
	case strings.Contains(lower, "usb"):
		return "USB"
	case strings.Contains(lower, "thunderbolt"):
		return "Thunderbolt"
	case strings.Contains(lower, "sas"):
		return "SAS"
	default:
		return strings.TrimSpace(raw)
	}
}
