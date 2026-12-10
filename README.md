<div align="center">

# SystemProfiler

**Cross-platform, zero-telemetry hardware & system profiler built for technicians, bench testing, and rapid diagnostics.**

[![Release](https://img.shields.io/github/v/release/YenothGroup/SystemProfiler?style=flat-square&color=00d2ff)](https://github.com/YenothGroup/SystemProfiler/releases)
[![License](https://img.shields.io/github/license/YenothGroup/SystemProfiler?style=flat-square&color=7b2cbf)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey?style=flat-square)](https://github.com/YenothGroup/SystemProfiler/releases)
[![Zero Telemetry](https://img.shields.io/badge/telemetry-none-success?style=flat-square)](#privacy--architecture)

[Download Latest Release](https://github.com/YenothGroup/SystemProfiler/releases) · [Report a Bug](https://github.com/YenothGroup/SystemProfiler/issues) · [Request a Feature](https://github.com/YenothGroup/SystemProfiler/issues)

</div>

---

## Overview

**SystemProfiler** is a standalone, offline-first system inspection and hardware reporting utility created by [Yenoth Software Group](https://github.com/YenothGroup). Designed for computer repair technicians, buy-in counter testing, and fleet audits, it extracts core hardware specifications, storage health, battery wear metrics, and OS details into a clean interface and exports formatted PDF diagnostic reports—with zero installation overhead and zero external network calls.

---

## Key Features

- **Portable Single-Binary Execution:** Run directly from a USB flash drive or network share without modifying host registry entries or installing dependencies.
- **Comprehensive Hardware Inspection:**
  - **System & Motherboard:** Manufacturer, model, serial number, BIOS/UEFI version, and uptime.
  - **CPU & Memory:** Processor architecture, core/thread counts, clock speeds, total RAM, and populated DIMM slot details.
  - **Storage & SMART Health:** Drive models, serial numbers, interfaces (NVMe/SATA/SAS/USB), media types (NVMe SSD/SSD/HDD), capacities, and cross-platform SMART diagnostics (health status, temperature, remaining life/wear %, power-on hours, reallocated/pending/uncorrectable sectors, and critical warnings) via native OS APIs (Linux NVMe ioctl/SG_IO/sysfs, Windows WMI Storage Reliability & SMART classes, macOS `system_profiler`/`diskutil`) with automatic `smartctl` enrichment when available.
  - **Graphics & Display:** Dedicated and integrated GPU identifiers, VRAM allocation, and active display resolutions.
  - **Battery Diagnostics:** Design capacity vs. full charge capacity, cycle count, and calculated wear level percentage (laptops/tablets).
  - **Network & OS:** Active network adapters, MAC/IP assignments, OS build version, and architecture.
- **One-Click PDF Diagnostic Reports:** Generate structured, printable hardware spec sheets ready for customer receipts, inventory records, or refurbishment logs.
- **100% Offline & Zero Telemetry:** Operates completely air-gapped. No analytics, crash dumps, or hardware fingerprints ever leave the machine.

---

## Quick Start

### Pre-Built Binaries (Recommended)

1. Navigate to the [**Releases**](https://github.com/YenothGroup/SystemProfiler/releases) page.
2. Download the executable for your target operating system:
   - **Windows:** `SystemProfiler-windows-amd64.exe`
   - **Linux:** `SystemProfiler-linux-amd64`
   - **macOS:** `SystemProfiler-darwin-universal`
3. Launch the binary directly (on Linux/macOS, run `chmod +x SystemProfiler-*` first).

### CLI & Headless Usage

Run directly from a terminal without launching the GUI:

```bash
# Print a storage drive SMART health summary
./SysProfiler --smart

# Export PDF and JSON diagnostic reports (both include SMART health telemetry)
./SysProfiler --pdf --json --output-dir ./reports
```

> **Note:** On Linux and Windows, running with elevated privileges (`sudo` / Run as Administrator) enables full low-level SMART telemetry (temperature, wear level, power-on hours, and bad sector counters). Without elevation, SystemProfiler gracefully falls back to basic OS health status and unprivileged sensors.

### Building from Source

```bash
git clone [https://github.com/YenothGroup/SystemProfiler.git](https://github.com/YenothGroup/SystemProfiler.git)
cd SystemProfiler
