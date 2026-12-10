package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"sysprofiler/internal/collector"
	"sysprofiler/internal/ui"
	"sysprofiler/report"
)

var outputDirFlag string

func main() {
	pdfPath := flag.String("pdf", "", "write a PDF report to a file or directory")
	jsonPath := flag.String("json", "", "write a JSON report to a file or directory")
	smartCheck := flag.Bool("smart", false, "print storage drive SMART health summary to stdout")
	quiet := flag.Bool("quiet", false, "suppress CLI status output")
	flag.StringVar(&outputDirFlag, "output-dir", "", "report output directory (default: current working directory)")
	flag.Parse()

	col := collector.NewPlatformCollector()
	pdfRequested := flagWasSet("pdf")
	jsonRequested := flagWasSet("json")

	if !pdfRequested && !jsonRequested && !*smartCheck {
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

	if *smartCheck {
		printSMARTSummary(specs.StorageDevices)
	}

	if !pdfRequested && !jsonRequested {
		return
	}

	baseDir, err := reportOutputDir(outputDirFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var failures []error
	if pdfRequested {
		out := resolveReportPath(*pdfPath, baseDir, ".pdf", specs)
		if err := report.GeneratePDFAt(specs, out); err != nil {
			failures = append(failures, fmt.Errorf("PDF export failed: %w", err))
		} else if !*quiet {
			fmt.Println(out)
		}
	}
	if jsonRequested {
		out := resolveReportPath(*jsonPath, baseDir, ".json", specs)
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

func printSMARTSummary(devices []collector.StorageDevice) {
	writeSMARTSummary(os.Stdout, devices)
}

func writeSMARTSummary(w io.Writer, devices []collector.StorageDevice) {
	if len(devices) == 0 {
		fmt.Fprintln(w, "No physical storage drives detected.")
		return
	}
	for _, d := range devices {
		sizeGB := float64(d.TotalBytes) / 1e9
		fmt.Fprintf(w, "%s (%.1f GB)\n", d.FormatDisplayName(), sizeGB)
		if d.DeviceName != "" {
			if d.SerialNumber != "" {
				fmt.Fprintf(w, "  Device: %s  |  Serial: %s\n", d.DeviceName, d.SerialNumber)
			} else {
				fmt.Fprintf(w, "  Device: %s\n", d.DeviceName)
			}
		}
		fmt.Fprintf(w, "  SMART:  %s\n", d.SMART.FormatSummary())
	}
}

func flagWasSet(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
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
	if err := os.MkdirAll(abs, 0755); err != nil {
		return "", fmt.Errorf("create report output directory: %w", err)
	}
	return abs, nil
}

func resolveReportPath(value, baseDir, extension string, specs *collector.SystemSpecs) string {
	if value == "" {
		if extension == ".pdf" {
			return filepath.Join(baseDir, report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now()))
		}
		name := report.Sanitize(specs.General.Model) + " - " + report.Sanitize(specs.General.SerialNumber) + ".json"
		return filepath.Join(baseDir, name)
	}
	if filepath.IsAbs(value) {
		if filepath.Ext(value) == "" {
			return filepath.Join(value, report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now()))
		}
		return filepath.Clean(value)
	}
	if filepath.Ext(value) == "" {
		if extension == ".json" {
			value = filepath.Join(value, report.Sanitize(specs.General.Model)+" - "+report.Sanitize(specs.General.SerialNumber)+".json")
		} else {
			value = filepath.Join(value, report.GenerateFilename(specs.General.Model, specs.General.SerialNumber, time.Now()))
		}
	}
	return filepath.Join(baseDir, value)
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
