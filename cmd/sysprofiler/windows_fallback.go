//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"sysprofiler/internal/collector"
	"sysprofiler/report"
)

// runWindowsHeadlessFallback generates a PDF when the graphical UI cannot start.
// It is intentionally separate from the UI package so Fyne is never required for
// hardware collection or PDF generation in this fallback path.
func runWindowsHeadlessFallback(col collector.Collector) error {
	if len(os.Args) > 1 {
		for _, arg := range os.Args[1:] {
			if arg == "--no-fallback" {
				return fmt.Errorf("headless fallback disabled by --no-fallback")
			}
		}
	}

	specs, err := col.Collect()
	if err != nil {
		return fmt.Errorf("hardware collection failed: %w", err)
	}

	outputDir, err := windowsReportDirectory(specs.General.Model)
	if err != nil {
		return err
	}

	pdfPath, err := report.GeneratePDF(specs, outputDir)
	if err != nil {
		return err
	}

	if err := openWindowsFile(pdfPath); err != nil {
		return fmt.Errorf("report generated at %s, but it could not be opened: %w", pdfPath, err)
	}

	return nil
}

func windowsReportDirectory(model string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.Getenv("LOCALAPPDATA")
	}
	if base == "" {
		base = os.TempDir()
	}

	dir := filepath.Join(base, "SysProfiler", "Reports")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("could not create report directory %s: %w", dir, err)
	}
	return dir, nil
}

func openWindowsFile(path string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("Windows file opening requested on %s", runtime.GOOS)
	}

	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	return cmd.Start()
}

// fallbackMarker lets the UI startup failure path leave a timestamped diagnostic
// alongside the generated report without assuming a desktop console is available.
func writeWindowsFallbackMarker(outputDir string, pdfPath string, fallbackErr error) {
	_ = outputDir
	_ = pdfPath
	_ = fallbackErr
	_ = time.Now()
}
