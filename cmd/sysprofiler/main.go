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

func main() {
	pdfPath := flag.String("pdf", "", "write a PDF report to this path")
	jsonPath := flag.String("json", "", "write a JSON report to this path")
	quiet := flag.Bool("quiet", false, "suppress CLI status output")
	flag.Parse()

	if *pdfPath == "" && *jsonPath == "" {
		col := collector.NewPlatformCollector()
		if err := runGUI(col); err != nil {
			fmt.Fprintf(os.Stderr, "SystemProfiler UI failed: %v\n", err)
			if fallbackErr := runWindowsFallback(col); fallbackErr != nil {
				fmt.Fprintf(os.Stderr, "Windows fallback failed: %v\n", fallbackErr)
				os.Exit(1)
			}
		}
		return
	}

	col := collector.NewPlatformCollector()
	specs, err := col.Collect()
	if err != nil {
		fmt.Fprintf(os.Stderr, "hardware collection failed: %v\n", err)
		os.Exit(1)
	}

	var failures []error
	if *pdfPath != "" {
		out := resolvePDFPath(*pdfPath, specs)
		if err := report.GeneratePDFAt(specs, out); err != nil {
			failures = append(failures, fmt.Errorf("PDF export failed: %w", err))
		} else if !*quiet {
			fmt.Println(out)
		}
	}

	if *jsonPath != "" {
		out := resolveJSONPath(*jsonPath, specs)
		if err := report.ExportJSON(specs, out); err != nil {
			failures = append(failures, fmt.Errorf("JSON export failed: %w", err))
		} else if !*quiet {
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

func resolvePDFPath(path string, specs *collector.SystemSpecs) string {
	if path == "" {
		path = report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now())
	}
	if filepath.Ext(path) == "" {
		path = filepath.Join(path, report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now()))
	}
	return path
}

func resolveJSONPath(path string, specs *collector.SystemSpecs) string {
	if filepath.Ext(path) == "" {
		return filepath.Join(path, report.Sanitize(specs.General.Model)+"-"+report.Sanitize(specs.General.SerialNumber)+".json")
	}
	return path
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
