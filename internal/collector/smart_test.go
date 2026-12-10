package collector

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestParseSmartctlJSON_HealthyNVMe(t *testing.T) {
	raw := []byte(`{
		"smartctl": {"exit_status": 0},
		"device": {"protocol": "NVMe"},
		"model_name": "Samsung SSD 980 PRO 1TB",
		"serial_number": "S5GXNX0R123456A",
		"user_capacity": {"bytes": 1000204886016},
		"smart_support": {"available": true, "enabled": true},
		"smart_status": {"passed": true},
		"temperature": {"current": 36},
		"power_on_time": {"hours": 1420},
		"power_cycle_count": 215,
		"nvme_smart_health_information_log": {
			"critical_warning": 0,
			"temperature": 36,
			"available_spare": 100,
			"available_spare_threshold": 10,
			"percentage_used": 3,
			"power_cycles": 215,
			"power_on_hours": 1420,
			"media_errors": 0
		}
	}`)

	status, meta := ParseSmartctlJSON(raw)
	if status.Status != SMARTStatusHealthy {
		t.Fatalf("Status = %q, want %q", status.Status, SMARTStatusHealthy)
	}
	if !status.Supported || !status.Available {
		t.Fatalf("expected Supported=true and Available=true, got %+v", status)
	}
	if status.TemperatureC == nil || *status.TemperatureC != 36 {
		t.Fatalf("TemperatureC = %v, want 36", status.TemperatureC)
	}
	if status.HealthPercent == nil || *status.HealthPercent != 97 {
		t.Fatalf("HealthPercent = %v, want 97", status.HealthPercent)
	}
	if status.WearLevelPercent == nil || *status.WearLevelPercent != 3 {
		t.Fatalf("WearLevelPercent = %v, want 3", status.WearLevelPercent)
	}
	if status.PowerOnHours == nil || *status.PowerOnHours != 1420 {
		t.Fatalf("PowerOnHours = %v, want 1420", status.PowerOnHours)
	}
	if meta.Model != "Samsung SSD 980 PRO 1TB" || meta.Interface != "NVMe" || meta.MediaType != "NVMe SSD" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	summary := status.FormatSummary()
	for _, want := range []string{"Healthy", "36°C", "97% Life", "1420 hrs"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary %q missing %q", summary, want)
		}
	}
}

func TestParseSmartctlJSON_FailingNVMe(t *testing.T) {
	raw := []byte(`{
		"smartctl": {"exit_status": 8},
		"device": {"protocol": "NVMe"},
		"model_name": "WD Black SN750",
		"smart_status": {"passed": false},
		"nvme_smart_health_information_log": {
			"critical_warning": 5,
			"temperature": 68,
			"percentage_used": 100,
			"media_errors": 14
		}
	}`)

	status, _ := ParseSmartctlJSON(raw)
	if status.Status != SMARTStatusFailed {
		t.Fatalf("Status = %q, want %q", status.Status, SMARTStatusFailed)
	}
	if status.Passed == nil || *status.Passed {
		t.Fatalf("expected Passed=false, got %v", status.Passed)
	}
	if !strings.Contains(status.CriticalWarning, "Available spare below threshold") ||
		!strings.Contains(status.CriticalWarning, "NVM subsystem reliability degraded") {
		t.Fatalf("unexpected CriticalWarning: %q", status.CriticalWarning)
	}
	if status.UncorrectableErrs == nil || *status.UncorrectableErrs != 14 {
		t.Fatalf("UncorrectableErrs = %v, want 14", status.UncorrectableErrs)
	}
}

func TestParseSmartctlJSON_WarningSATA(t *testing.T) {
	raw := []byte(`{
		"smartctl": {"exit_status": 0},
		"device": {"protocol": "ATA"},
		"model_name": "Crucial MX500 500GB",
		"rotation_rate": 0,
		"smart_support": {"available": true, "enabled": true},
		"smart_status": {"passed": true},
		"ata_smart_attributes": {
			"table": [
				{"id": 5, "name": "Reallocated_Sector_Ct", "value": 98, "worst": 98, "thresh": 10, "when_failed": "", "raw": {"value": 4}},
				{"id": 9, "name": "Power_On_Hours", "value": 99, "worst": 99, "thresh": 0, "when_failed": "", "raw": {"value": 8500}},
				{"id": 194, "name": "Temperature_Celsius", "value": 60, "worst": 50, "thresh": 0, "when_failed": "", "raw": {"value": 41}},
				{"id": 197, "name": "Current_Pending_Sector", "value": 100, "worst": 100, "thresh": 0, "when_failed": "", "raw": {"value": 2}},
				{"id": 202, "name": "Percent_Lifetime_Remain", "value": 86, "worst": 86, "thresh": 1, "when_failed": "", "raw": {"value": 14}}
			]
		}
	}`)

	status, meta := ParseSmartctlJSON(raw)
	if status.Status != SMARTStatusWarning {
		t.Fatalf("Status = %q, want %q", status.Status, SMARTStatusWarning)
	}
	if meta.Interface != "SATA" || meta.MediaType != "SSD" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if status.ReallocatedSectors == nil || *status.ReallocatedSectors != 4 {
		t.Fatalf("ReallocatedSectors = %v, want 4", status.ReallocatedSectors)
	}
	if status.PendingSectors == nil || *status.PendingSectors != 2 {
		t.Fatalf("PendingSectors = %v, want 2", status.PendingSectors)
	}
	if status.HealthPercent == nil || *status.HealthPercent != 86 {
		t.Fatalf("HealthPercent = %v, want 86", status.HealthPercent)
	}
	if status.TemperatureC == nil || *status.TemperatureC != 41 {
		t.Fatalf("TemperatureC = %v, want 41", status.TemperatureC)
	}
}

func TestParseSmartctlJSON_PermissionDeniedAndUnsupported(t *testing.T) {
	permRaw := []byte(`{
		"smartctl": {
			"exit_status": 2,
			"messages": [{"string": "Smartctl open device: /dev/nvme0n1 failed: Permission denied", "severity": "error"}]
		}
	}`)
	permStatus, _ := ParseSmartctlJSON(permRaw)
	if permStatus.Status != SMARTStatusUnavailable {
		t.Fatalf("Status = %q, want %q", permStatus.Status, SMARTStatusUnavailable)
	}
	if !strings.Contains(strings.ToLower(permStatus.Error), "privileges") {
		t.Fatalf("expected privilege error note, got %q", permStatus.Error)
	}

	unsupRaw := []byte(`{
		"smartctl": {
			"exit_status": 4,
			"messages": [{"string": "Device does not support SMART", "severity": "error"}]
		},
		"smart_support": {"available": false, "enabled": false}
	}`)
	unsupStatus, _ := ParseSmartctlJSON(unsupRaw)
	if unsupStatus.Status != SMARTStatusUnsupported {
		t.Fatalf("Status = %q, want %q", unsupStatus.Status, SMARTStatusUnsupported)
	}
}

func TestParseNVMeSMARTLog(t *testing.T) {
	if got := ParseNVMeSMARTLog(make([]byte, 16)); got.Status != SMARTStatusUnavailable {
		t.Fatalf("short buffer Status = %q, want %q", got.Status, SMARTStatusUnavailable)
	}

	buf := make([]byte, 512)
	buf[0] = 0                                        // critical warning = none
	binary.LittleEndian.PutUint16(buf[1:3], 312)      // 312 K = 39 C
	buf[3] = 100                                      // available spare
	buf[4] = 10                                       // spare threshold
	buf[5] = 12                                       // percentage used = 12% -> 88% life
	binary.LittleEndian.PutUint64(buf[112:120], 95)   // power cycles
	binary.LittleEndian.PutUint64(buf[128:136], 3200) // power-on hours
	binary.LittleEndian.PutUint64(buf[160:168], 0)    // media errors

	status := ParseNVMeSMARTLog(buf)
	if status.Status != SMARTStatusHealthy {
		t.Fatalf("Status = %q, want %q", status.Status, SMARTStatusHealthy)
	}
	if status.TemperatureC == nil || *status.TemperatureC != 39 {
		t.Fatalf("TemperatureC = %v, want 39", status.TemperatureC)
	}
	if status.HealthPercent == nil || *status.HealthPercent != 88 {
		t.Fatalf("HealthPercent = %v, want 88", status.HealthPercent)
	}
	if status.PowerOnHours == nil || *status.PowerOnHours != 3200 {
		t.Fatalf("PowerOnHours = %v, want 3200", status.PowerOnHours)
	}
	if status.PowerCycleCount == nil || *status.PowerCycleCount != 95 {
		t.Fatalf("PowerCycleCount = %v, want 95", status.PowerCycleCount)
	}

	// Simulate read-only critical warning + wear > 100%
	buf[0] = 0x08
	buf[5] = 105
	failing := ParseNVMeSMARTLog(buf)
	if failing.Status != SMARTStatusFailed {
		t.Fatalf("failing Status = %q, want %q", failing.Status, SMARTStatusFailed)
	}
	if failing.HealthPercent == nil || *failing.HealthPercent != 0 {
		t.Fatalf("failing HealthPercent = %v, want 0", failing.HealthPercent)
	}
	if !strings.Contains(failing.CriticalWarning, "read-only mode") {
		t.Fatalf("unexpected CriticalWarning: %q", failing.CriticalWarning)
	}
}

func TestParseATASMARTAttributes(t *testing.T) {
	data := make([]byte, 512)
	thresh := make([]byte, 512)

	writeAttr := func(slot int, id uint8, flags uint16, current uint8, raw uint64, threshold uint8) {
		off := 2 + slot*12
		data[off] = id
		binary.LittleEndian.PutUint16(data[off+1:off+3], flags)
		data[off+3] = current
		data[off+4] = current
		var rawBuf [8]byte
		binary.LittleEndian.PutUint64(rawBuf[:], raw)
		copy(data[off+5:off+11], rawBuf[:6])

		thresh[off] = id
		thresh[off+1] = threshold
	}

	writeAttr(0, 5, 0x0033, 100, 0, 10)  // Reallocated sectors = 0
	writeAttr(1, 9, 0x0032, 99, 4500, 0) // Power-On Hours = 4500
	writeAttr(2, 12, 0x0032, 99, 310, 0) // Power cycles = 310
	writeAttr(3, 194, 0x0022, 65, 35, 0) // Temp = 35C
	writeAttr(4, 231, 0x0013, 94, 6, 10) // SSD Life Left = 94%
	writeAttr(5, 197, 0x0012, 100, 0, 0) // Pending sectors = 0
	writeAttr(6, 198, 0x0010, 100, 0, 0) // Offline uncorrectable = 0

	healthy := ParseATASMARTAttributes(data, thresh, "wmi-smart")
	if healthy.Status != SMARTStatusHealthy {
		t.Fatalf("Status = %q, want %q", healthy.Status, SMARTStatusHealthy)
	}
	if healthy.TemperatureC == nil || *healthy.TemperatureC != 35 {
		t.Fatalf("TemperatureC = %v, want 35", healthy.TemperatureC)
	}
	if healthy.HealthPercent == nil || *healthy.HealthPercent != 94 {
		t.Fatalf("HealthPercent = %v, want 94", healthy.HealthPercent)
	}
	if healthy.PowerOnHours == nil || *healthy.PowerOnHours != 4500 {
		t.Fatalf("PowerOnHours = %v, want 4500", healthy.PowerOnHours)
	}

	// Trigger pre-fail threshold breach on attribute 5 (reallocated sectors).
	writeAttr(0, 5, 0x0033, 8, 120, 10)
	failed := ParseATASMARTAttributes(data, thresh, "wmi-smart")
	if failed.Status != SMARTStatusFailed {
		t.Fatalf("breached Status = %q, want %q", failed.Status, SMARTStatusFailed)
	}
	if failed.ReallocatedSectors == nil || *failed.ReallocatedSectors != 120 {
		t.Fatalf("ReallocatedSectors = %v, want 120", failed.ReallocatedSectors)
	}
}

func TestParseNVMeCLIJSON(t *testing.T) {
	raw := []byte(`{
		"critical_warning": 0,
		"temperature": 315,
		"percent_used": 5,
		"power_cycles": 44,
		"power_on_hours": 612,
		"media_errors": 0
	}`)
	status := ParseNVMeCLIJSON(raw)
	if status.Status != SMARTStatusHealthy {
		t.Fatalf("Status = %q, want %q", status.Status, SMARTStatusHealthy)
	}
	if status.TemperatureC == nil || *status.TemperatureC != 42 {
		t.Fatalf("TemperatureC = %v, want 42 (315K - 273)", status.TemperatureC)
	}
	if status.HealthPercent == nil || *status.HealthPercent != 95 {
		t.Fatalf("HealthPercent = %v, want 95", status.HealthPercent)
	}
}

func TestParseDiskutilInfo(t *testing.T) {
	output := `
   Device Identifier:         disk0
   Device / Media Name:       APPLE SSD AP0512Q
   Protocol:                  Apple Fabric
   Solid State:               Yes
   Disk Size:                 500.3 GB (500277792768 Bytes) (exactly 977105064 512-Byte-Units)
   SMART Status:              Verified
`
	status, meta := ParseDiskutilInfo(output)
	if status.Status != SMARTStatusHealthy {
		t.Fatalf("Status = %q, want %q", status.Status, SMARTStatusHealthy)
	}
	if meta.Model != "APPLE SSD AP0512Q" || meta.Interface != "NVMe" || meta.MediaType != "NVMe SSD" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.Capacity != 500277792768 {
		t.Fatalf("Capacity = %d, want 500277792768", meta.Capacity)
	}

	failingOutput := `
   Device / Media Name:       HGST HTS541010A9E680
   Protocol:                  SATA
   Solid State:               No
   SMART Status:              Failing
`
	failStatus, failMeta := ParseDiskutilInfo(failingOutput)
	if failStatus.Status != SMARTStatusFailed {
		t.Fatalf("Status = %q, want %q", failStatus.Status, SMARTStatusFailed)
	}
	if failMeta.Interface != "SATA" || failMeta.MediaType != "HDD" {
		t.Fatalf("unexpected failMeta: %+v", failMeta)
	}
}

func TestMergeSMARTStatusAndDisplayName(t *testing.T) {
	base := NormalizeOSSMARTString("OK", "wmi-diskdrive")
	extra := SMARTStatus{
		Supported:    true,
		Available:    true,
		TemperatureC: intPtr(65),
		PowerOnHours: uint64Ptr(900),
		Source:       "wmi-storage",
	}
	merged := MergeSMARTStatus(base, extra)
	if merged.Status != SMARTStatusWarning {
		t.Fatalf("merged Status = %q, want %q due to 65C temp", merged.Status, SMARTStatusWarning)
	}
	if merged.TemperatureC == nil || *merged.TemperatureC != 65 {
		t.Fatalf("TemperatureC = %v, want 65", merged.TemperatureC)
	}
	if !strings.Contains(merged.Source, "wmi-diskdrive") || !strings.Contains(merged.Source, "wmi-storage") {
		t.Fatalf("unexpected merged Source: %q", merged.Source)
	}

	dev := StorageDevice{
		DeviceName: "/dev/nvme0n1",
		Model:      "Samsung 980 PRO",
		Interface:  "NVMe",
		MediaType:  "NVMe SSD",
	}
	if got := dev.FormatDisplayName(); got != "Samsung 980 PRO [NVMe / NVMe SSD]" {
		t.Fatalf("FormatDisplayName() = %q", got)
	}
}
