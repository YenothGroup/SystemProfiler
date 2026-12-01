//go:build !windows

package main

import (
	"fmt"

	"sysprofiler/internal/collector"
)

func runWindowsFallback(_ collector.Collector) error {
	return fmt.Errorf("Windows fallback is only available on Windows")
}
