package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"sysprofiler/internal/collector"
	"sysprofiler/internal/ui"
	"sysprofiler/report"
)

var outputDirFlag string

func main() {
	var pdfPath, jsonPath string
	var quiet bool
	flag.StringVar(&pdfPath, "pdf", "", "write a PDF report (a filename or directory; empty uses a generated filename)")
	flag.StringVar(&jsonPath, "json", "", "write a JSON report (a filename or directory; empty uses a generated filename)")
	flag.StringVar(&outputDirFlag, "output-dir", "", "directory for relative report paths (default: current working directory)")
	flag.BoolVar(&quiet, "quiet", false, "suppress CLI status output")
	flag.Parse()

	var wantsPDF, wantsJSON bool
	flag.Visit(func(f *flag.Flag) {
		wantsPDF = wantsPDF || f.Name == "pdf"
		wantsJSON = wantsJSON || f.Name == "json"
	})

	col := collector.NewPlatformCollector()
	if !wantsPDF && !wantsJSON {
		if err := runGUI(col); err != nil {
			fmt.Fprintf(os.Stderr, "SystemProfiler UI failed: %v\n", err)
			if fallbackErr := runWindowsFallback(col); fallbackErr != nil {
				fmt.Fprintf(os.Stderr, "Windows fallback failed: %v\n", fallbackErr)
				os.Exit(1)
			}
		}
		return
	}

	specs, err := col.Collect()
	if err != nil {
		fmt.Fprintf(os.Stderr, "hardware collection failed: %v\n", err)
		os.Exit(1)
	}

	baseDir, err := reportOutputDir(outputDirFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var failures []error
	if wantsPDF {
		out := resolvePDFPath(pdfPath, baseDir, specs)
		if err := report.GeneratePDFAt(specs, out); err != nil {
			failures = append(failures, fmt.Errorf("PDF export failed: %w", err))
		} else if !quiet {
			fmt.Println(out)
		}
	}
	if wantsJSON {
		out := resolveJSONPath(jsonPath, baseDir, specs)
		if err := report.ExportJSON(specs, out); err != nil {
			failures = append(failures, fmt.Errorf("JSON export failed: %w", err))
		} else if !quiet {
			fmt.Println(out)
		}
	}
	if len(failures) > 0 {
		for _, exportErr := range failures {
			fmt.Fprintln(os.Stderr, exportErr)
		}
		os.Exit(1)
	}
}

func reportOutputDir(configured string) (string, error) {
	if configured == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("get current working directory: %w", err)
		}
		configured = cwd
	}
	abs, err := filepath.Abs(configured)
	if err != nil {
		return "", fmt.Errorf("resolve report output directory: %w", err)
	}
	return abs, nil
}

func resolvePDFPath(path, outputDir string, specs *collector.SystemSpecs) string {
	if path == "" {
		return filepath.Join(outputDir, report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now()))
	}
	if filepath.Ext(path) == "" {
		return filepath.Join(resolvePath(path, outputDir), report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now()))
	}
	return resolvePath(path, outputDir)
}

func resolveJSONPath(path, outputDir string, specs *collector.SystemSpecs) string {
	if path == "" {
		path = report.Sanitize(specs.General.Model) + " - " + report.Sanitize(specs.General.SerialNumber) + ".json"
	}
	if filepath.Ext(path) == "" {
		path = filepath.Join(path, report.Sanitize(specs.General.Model)+" - "+report.Sanitize(specs.General.SerialNumber)+".json")
	}
	return resolvePath(path, outputDir)
}

func resolvePath(path, outputDir string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(outputDir, path)
}

func runGUI(col collector.Collector) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic while starting UI: %v", recovered)
		}
	}()
	ui.RunApp(col)
	return nil
}
