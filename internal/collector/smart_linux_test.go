//go:build linux

package collector

import "testing"

func TestNVMeControllerName(t *testing.T) {
	tests := map[string]string{
		"nvme0n1":  "nvme0",
		"nvme12n1": "nvme12",
		"nvme0":    "nvme0",
		"sda":      "sda",
	}
	for in, want := range tests {
		if got := nvmeControllerName(in); got != want {
			t.Errorf("nvmeControllerName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinuxPartitionParent(t *testing.T) {
	tests := map[string]string{
		"nvme0n1p1":  "nvme0n1",
		"nvme0n1p12": "nvme0n1",
		"nvme0n1":    "nvme0n1",
		"mmcblk0p2":  "mmcblk0",
		"sda1":       "sda",
		"vda2":       "vda",
	}
	for in, want := range tests {
		if got := linuxPartitionParent(in); got != want {
			t.Errorf("linuxPartitionParent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShouldSkipLinuxBlockDevice(t *testing.T) {
	for _, dev := range []string{"loop0", "ram0", "dm-0", "md0", "zram0", "sr0", "nbd0"} {
		if !shouldSkipLinuxBlockDevice(dev) {
			t.Errorf("expected %q to be skipped", dev)
		}
	}
	for _, dev := range []string{"sda", "nvme0n1", "vda", "mmcblk0"} {
		if shouldSkipLinuxBlockDevice(dev) {
			t.Errorf("expected %q NOT to be skipped", dev)
		}
	}
}
