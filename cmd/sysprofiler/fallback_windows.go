//go:build windows

package main

import "sysprofiler/internal/collector"

func runWindowsFallback(col collector.Collector) error {
	return runWindowsHeadlessFallback(col)
}
