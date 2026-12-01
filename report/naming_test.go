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
		name  string
		input string
		want  string
	}{
		{"normal", "Laptop Model", "Laptop Model"},
		{"invalid characters", `Bad<>:"/\|?*Name`, "Bad__________Name"},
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
	specs := &collector.SystemSpecs{}
	specs.General.Model = "Test Model"
	path := filepath.Join(t.TempDir(), "report.json")
	if err := ExportJSON(specs, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
