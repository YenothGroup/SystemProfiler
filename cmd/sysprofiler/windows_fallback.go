//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"sysprofiler/internal/collector"
	"sysprofiler/report"
)

// runWindowsHeadlessFallback collects hardware information and opens a PDF if
// the Fyne UI cannot start. It writes in the configured output directory, or
// the current working directory by default.
func runWindowsHeadlessFallback(col collector.Collector) error {
	specs, err := col.Collect()
	if err != nil {
		return fmt.Errorf("hardware collection failed: %w", err)
	}

	outputDir, err := reportOutputDir(outputDirFlag)
	if err != nil {
		return err
	}
	filename := report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, timeNow())
	pdfPath := filepath.Join(outputDir, filename)
	if err := report.GeneratePDFAt(specs, pdfPath); err != nil {
		return err
	}
	if err := openWindowsFile(pdfPath); err != nil {
		return fmt.Errorf("report generated at %s, but it could not be opened: %w", pdfPath, err)
	}
	return nil
}

func openWindowsFile(path string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("Windows file opening requested on %s", runtime.GOOS)
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", path).Start()
}

var timeNow = func() time.Time { return time.Now() }

var _ = os.Getenv
