package report

import (
	"encoding/json"
	"os"
	"path/filepath"

	"sysprofiler/internal/collector"
)

// ExportJSON writes indented, machine-readable hardware specifications.
func ExportJSON(info *collector.SystemSpecs, outPath string) error {
	if info == nil {
		return fmt.Errorf("system specifications are nil")
	}
	if dir := filepath.Dir(outPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	payload, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return os.WriteFile(outPath, payload, 0644)
}
