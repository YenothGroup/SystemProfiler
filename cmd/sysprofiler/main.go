package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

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
		if err := runGUI(); err != nil {
			fmt.Fprintf(os.Stderr, "SystemProfiler UI failed: %v\n", err)
			if fallbackErr := runWindowsFallback(collector.NewPlatformCollector()); fallbackErr != nil {
				fmt.Fprintf(os.Stderr, "Windows fallback failed: %v\n", fallbackErr)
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
		out := *pdfPath
		if out == "" || filepath.Ext(out) == "" {
			out = report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, specsTime())
		}
		if err := os.MkdirAll(filepath.Dir(out), 0755); err == nil {
			if _, err := report.GeneratePDF(specs, filepath.Dir(out)); err != nil {
				failures = append(failures, fmt.Errorf("PDF export failed: %w", err))
			} else if !*quiet {
				fmt.Println(out)
			}
		} else {
			failures = append(failures, err)
		}
	}

	if *jsonPath != "" {
		out := *jsonPath
		if filepath.Ext(out) == "" {
			out = report.Sanitize(specs.General.Model) + "-" + report.Sanitize(specs.General.SerialNumber) + ".json"
		}
		if err := report.ExportJSON(specs, out); err != nil {
			failures = append(failures, fmt.Errorf("JSON export failed: %w", err))
		} else if !*quiet {
			fmt.Println(out)
		}
	}

	if len(failures) > 0 {
		for _, err := range failures {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func runGUI() (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic while starting UI: %v", recovered)
		}
	}()
	ui.RunApp(collector.NewPlatformCollector())
	return nil
}

func specsTime() (t interface{ }) { return nil }

// runWindowsFallback and runWindowsFallbackAvailable are supplied in platform files.
var runWindowsFallback = func(collector.Collector) error { return nil }

var _ = runtime.GOOS
