package sysinfo

import (
	"strings"
	"testing"
	"time"
)

func TestParseMemInfoAndLoadAndUptime(t *testing.T) {
	memRaw := `MemTotal:       16384000 kB
MemFree:         2048000 kB
MemAvailable:   12288000 kB
Buffers:          512000 kB
`
	mem, err := ParseMemInfo(strings.NewReader(memRaw))
	if err != nil {
		t.Fatalf("ParseMemInfo failed: %v", err)
	}
	if mem.TotalMiB != 16000 || mem.AvailableMiB != 12000 || mem.UsedMiB != 4000 {
		t.Fatalf("unexpected memory stats: %+v", mem)
	}
	if mem.UsedPercent < 24.9 || mem.UsedPercent > 25.1 {
		t.Fatalf("expected ~25%% memory usage, got %.2f%%", mem.UsedPercent)
	}

	load, err := ParseLoadAvg(strings.NewReader("1.25 0.90 0.75 2/412 1903\n"))
	if err != nil {
		t.Fatalf("ParseLoadAvg failed: %v", err)
	}
	if load.Load1 != 1.25 || load.Load5 != 0.90 || load.Load15 != 0.75 {
		t.Fatalf("unexpected loadavg: %+v", load)
	}

	up, err := ParseUptime(strings.NewReader("90061.55 1234.00\n"))
	if err != nil {
		t.Fatalf("ParseUptime failed: %v", err)
	}
	if up < 25*time.Hour {
		t.Fatalf("expected >= 25h uptime, got %v", up)
	}
	if got := FormatDuration(up); got != "1d 01h 01m" {
		t.Fatalf("unexpected formatted duration: %q", got)
	}
}

func TestCollectHostSnapshot(t *testing.T) {
	snap, err := Collect("/")
	if err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if snap.CPUCores <= 0 || snap.Disk.TotalGiB <= 0 {
		t.Fatalf("expected positive cores and disk size, got %+v", snap)
	}
	if bar := RenderBar(50, 10); bar != "#####-----" {
		t.Fatalf("unexpected RenderBar output: %q", bar)
	}
}
