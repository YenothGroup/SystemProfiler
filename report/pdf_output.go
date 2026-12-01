package report

import (
	"fmt"
	"os"
	"path/filepath"

	"sysprofiler/internal/collector"
)

// GeneratePDFAt creates a PDF report at the exact requested path. The report is
// first generated in a temporary directory on the destination filesystem, then
// copied to the requested filename so the existing GeneratePDF renderer remains
// the single source of PDF content.
func GeneratePDFAt(specs *collector.SystemSpecs, outputPath string) error {
	if specs == nil {
		return fmt.Errorf("system specifications are nil")
	}
	if outputPath == "" {
		return fmt.Errorf("output path is empty")
	}

	outputPath, err := filepath.Abs(outputPath)
	if err != nil {
		return fmt.Errorf("resolve PDF output path: %w", err)
	}
	outputDir := filepath.Dir(outputPath)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("create PDF output directory: %w", err)
	}

	tempDir, err := os.MkdirTemp(outputDir, ".sysprofiler-pdf-*")
	if err != nil {
		return fmt.Errorf("create temporary PDF directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	generatedPath, err := GeneratePDF(specs, tempDir)
	if err != nil {
		return err
	}
	pdf, err := os.ReadFile(generatedPath)
	if err != nil {
		return fmt.Errorf("read generated PDF: %w", err)
	}
	if err := os.WriteFile(outputPath, pdf, 0644); err != nil {
		return fmt.Errorf("write PDF report to %s: %w", outputPath, err)
	}
	return nil
}
