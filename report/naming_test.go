package report

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"sysprofiler/internal/collector"
)

func TestSanitize(t *testing.T) {
	tests := []struct {
		name, input, want string
	}{
		{"normal", "Laptop Model", "Laptop Model"},
		{"invalid characters", `Bad<>:"/\\|?*Name`, "Bad__________Name"},
		{"empty", "   ", "Unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sanitize(tt.input); got != tt.want {
				t.Fatalf("Sanitize(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestGenerateFilename(t *testing.T) {
	tm := time.Date(2026, 12, 1, 14, 5, 9, 0, time.UTC)
	got := GenerateFilename("My: Laptop", "", tm)
	want := "My_ Laptop - Unknown - 2026-12-01_14-05-09.pdf"
	if got != want {
		t.Fatalf("GenerateFilename() = %q, want %q", got, want)
	}
}

func TestExportJSON(t *testing.T) {
	temp := 38
	health := 96
	hours := uint64(1234)
	specs := &collector.SystemSpecs{}
	specs.General.Model = "Test Model"
	specs.StorageDevices = []collector.StorageDevice{
		{
			DeviceName:   "/dev/nvme0n1",
			Model:        "Samsung 980 PRO",
			SerialNumber: "S5GX12345",
			Interface:    "NVMe",
			MediaType:    "NVMe SSD",
			TotalBytes:   1000204886016,
			SMART: collector.SMARTStatus{
				Supported:     true,
				Available:     true,
				Status:        collector.SMARTStatusHealthy,
				HealthPercent: &health,
				TemperatureC:  &temp,
				PowerOnHours:  &hours,
				Source:        "smartctl",
			},
		},
	}

	path := filepath.Join(t.TempDir(), "report.json")
	if err := ExportJSON(specs, path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"smart"`, `"Healthy"`, `"temperature_c": 38`, `"health_percent": 96`} {
		if !containsString(string(raw), want) {
			t.Fatalf("JSON report missing %s", want)
		}
	}
}

func TestGeneratePDFWithSMARTHealth(t *testing.T) {
	tempOK := 35
	lifeOK := 98
	hoursOK := uint64(820)
	tempHot := 64
	reallocated := uint64(3)
	mediaErrs := uint64(12)

	specs := &collector.SystemSpecs{}
	specs.General.Manufacturer = "Yenoth"
	specs.General.Model = "BenchTest Pro"
	specs.General.SerialNumber = "YT-001"
	specs.General.OS = "Linux"
	specs.StorageDevices = []collector.StorageDevice{
		{
			DeviceName:   "/dev/nvme0n1",
			Model:        "Samsung 980 PRO 1TB",
			SerialNumber: "S5GX001",
			Interface:    "NVMe",
			MediaType:    "NVMe SSD",
			TotalBytes:   1000204886016,
			SMART: collector.SMARTStatus{
				Supported:     true,
				Available:     true,
				Status:        collector.SMARTStatusHealthy,
				HealthPercent: &lifeOK,
				TemperatureC:  &tempOK,
				PowerOnHours:  &hoursOK,
			},
		},
		{
			DeviceName: "/dev/sda",
			Model:      "Crucial MX500",
			Interface:  "SATA",
			MediaType:  "SSD",
			TotalBytes: 500107862016,
			SMART: collector.SMARTStatus{
				Supported:          true,
				Available:          true,
				Status:             collector.SMARTStatusWarning,
				TemperatureC:       &tempHot,
				ReallocatedSectors: &reallocated,
				CriticalWarning:    "Reallocated sectors: 3",
			},
		},
		{
			DeviceName: "/dev/sdb",
			Model:      "WDC WD10EZEX",
			Interface:  "SATA",
			MediaType:  "HDD",
			TotalBytes: 1000204886016,
			SMART: collector.SMARTStatus{
				Supported:         true,
				Available:         true,
				Status:            collector.SMARTStatusFailed,
				UncorrectableErrs: &mediaErrs,
				CriticalWarning:   "SMART failure predicted",
			},
		},
		{
			DeviceName: "/dev/vda",
			Model:      "VirtIO Disk",
			Interface:  "VirtIO",
			TotalBytes: 107374182400,
			SMART: collector.SMARTStatus{
				Supported: false,
				Available: false,
				Status:    collector.SMARTStatusUnsupported,
				Error:     "Virtual block device does not expose SMART",
			},
		},
	}

	pdfPath := filepath.Join(t.TempDir(), "smart-report.pdf")
	if err := GeneratePDFAt(specs, pdfPath); err != nil {
		t.Fatalf("GeneratePDFAt failed: %v", err)
	}
	info, err := os.Stat(pdfPath)
	if err != nil {
		t.Fatalf("expected PDF file at %s: %v", pdfPath, err)
	}
	if info.Size() == 0 {
		t.Fatal("generated PDF is empty")
	}
}

func containsString(s, substr string) bool {
	return len(substr) == 0 || (len(s) >= len(substr) && indexString(s, substr) >= 0)
}

func indexString(s, substr string) int {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
