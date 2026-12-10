package main

import (
	"bytes"
	"strings"
	"testing"

	"sysprofiler/internal/collector"
)

func TestWriteSMARTSummary(t *testing.T) {
	var empty bytes.Buffer
	writeSMARTSummary(&empty, nil)
	if !strings.Contains(empty.String(), "No physical storage drives detected") {
		t.Fatalf("unexpected empty output: %q", empty.String())
	}

	temp := 37
	life := 95
	hours := uint64(540)
	devices := []collector.StorageDevice{
		{
			DeviceName:   "/dev/nvme0n1",
			Model:        "Samsung 980 PRO",
			SerialNumber: "S5GX001",
			Interface:    "NVMe",
			MediaType:    "NVMe SSD",
			TotalBytes:   1000204886016,
			SMART: collector.SMARTStatus{
				Supported:     true,
				Available:     true,
				Status:        collector.SMARTStatusHealthy,
				TemperatureC:  &temp,
				HealthPercent: &life,
				PowerOnHours:  &hours,
			},
		},
	}

	var buf bytes.Buffer
	writeSMARTSummary(&buf, devices)
	out := buf.String()
	for _, want := range []string{
		"Samsung 980 PRO [NVMe / NVMe SSD]",
		"1000.2 GB",
		"/dev/nvme0n1",
		"S5GX001",
		"Healthy",
		"37°C",
		"95% Life",
		"540 hrs",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("SMART summary output missing %q:\n%s", want, out)
		}
	}
}
