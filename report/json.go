package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"sysprofiler/internal/collector"
)

// ExportJSON writes indented, machine-readable hardware specifications.
func ExportJSON(info *collector.SystemSpecs, outPath string) error {
	if info == nil {
		return fmt.Errorf("system specifications are nil")
	}
	if outPath == "" {
		return fmt.Errorf("output path is empty")
	}
	if dir := filepath.Dir(outPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	payload, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal hardware specifications: %w", err)
	}
	payload = append(payload, '\n')
	if err := os.WriteFile(outPath, payload, 0644); err != nil {
		return fmt.Errorf("write JSON report: %w", err)
	}
	return nil
}
