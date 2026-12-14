package sysinfo

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// MemStats represents Linux memory capacity in MiB.
type MemStats struct {
	TotalMiB     uint64  `json:"total_mib"`
	AvailableMiB uint64  `json:"available_mib"`
	UsedMiB      uint64  `json:"used_mib"`
	UsedPercent  float64 `json:"used_percent"`
}

// LoadStats represents 1m/5m/15m host load averages.
type LoadStats struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// DiskStats represents filesystem usage for the watched mount point.
type DiskStats struct {
	Path        string  `json:"path"`
	TotalGiB    float64 `json:"total_gib"`
	FreeGiB     float64 `json:"free_gib"`
	UsedGiB     float64 `json:"used_gib"`
	UsedPercent float64 `json:"used_percent"`
}

// Snapshot aggregates live host metrics.
type Snapshot struct {
	Hostname  string        `json:"hostname"`
	OS        string        `json:"os"`
	Arch      string        `json:"arch"`
	CPUCores  int           `json:"cpu_cores"`
	Uptime    time.Duration `json:"uptime_ns"`
	UptimeStr string        `json:"uptime"`
	Load      LoadStats     `json:"load"`
	Memory    MemStats      `json:"memory"`
	Disk      DiskStats     `json:"disk"`
	Timestamp time.Time     `json:"timestamp"`
}

// Collect gathers live host telemetry from /proc and statfs.
func Collect(diskPath string) (Snapshot, error) {
	if diskPath == "" {
		diskPath = "/"
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "localhost"
	}

	snap := Snapshot{
		Hostname:  host,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		CPUCores:  runtime.NumCPU(),
		Timestamp: time.Now().UTC(),
	}

	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		snap.Memory, _ = ParseMemInfo(f)
	}

	if f, err := os.Open("/proc/loadavg"); err == nil {
		defer f.Close()
		snap.Load, _ = ParseLoadAvg(f)
	}

	if f, err := os.Open("/proc/uptime"); err == nil {
		defer f.Close()
		if up, err := ParseUptime(f); err == nil {
			snap.Uptime = up
			snap.UptimeStr = FormatDuration(up)
		}
	}
	if snap.UptimeStr == "" {
		snap.UptimeStr = "unknown"
	}

	disk, err := ReadDisk(diskPath)
	if err != nil {
		return snap, err
	}
	snap.Disk = disk
	return snap, nil
}

// ParseMemInfo extracts MemTotal and MemAvailable from /proc/meminfo format.
func ParseMemInfo(r io.Reader) (MemStats, error) {
	var totalKiB, availKiB, freeKiB uint64
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKiB = val
		case "MemAvailable:":
			availKiB = val
		case "MemFree:":
			freeKiB = val
		}
	}
	if err := scanner.Err(); err != nil {
		return MemStats{}, err
	}
	if totalKiB == 0 {
		return MemStats{}, fmt.Errorf("MemTotal not found")
	}
	if availKiB == 0 && freeKiB > 0 {
		availKiB = freeKiB
	}
	var usedKiB uint64
	if totalKiB > availKiB {
		usedKiB = totalKiB - availKiB
	}
	pct := (float64(usedKiB) / float64(totalKiB)) * 100.0
	return MemStats{
		TotalMiB:     totalKiB / 1024,
		AvailableMiB: availKiB / 1024,
		UsedMiB:      usedKiB / 1024,
		UsedPercent:  pct,
	}, nil
}

// ParseLoadAvg extracts 1m, 5m, 15m load averages from /proc/loadavg format.
func ParseLoadAvg(r io.Reader) (LoadStats, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 256))
	if err != nil {
		return LoadStats{}, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return LoadStats{}, fmt.Errorf("invalid loadavg format")
	}
	l1, err1 := strconv.ParseFloat(fields[0], 64)
	l5, err2 := strconv.ParseFloat(fields[1], 64)
	l15, err3 := strconv.ParseFloat(fields[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return LoadStats{}, fmt.Errorf("failed parsing load numbers")
	}
	return LoadStats{Load1: l1, Load5: l5, Load15: l15}, nil
}

// ParseUptime parses the first column (uptime seconds) from /proc/uptime.
func ParseUptime(r io.Reader) (time.Duration, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 128))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 1 {
		return 0, fmt.Errorf("empty uptime")
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(secs * float64(time.Second)), nil
}

// ReadDisk calls syscall.Statfs on the target mount point.
func ReadDisk(path string) (DiskStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskStats{Path: path}, err
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	freeAvail := st.Bavail * bsize
	freeAll := st.Bfree * bsize
	var used uint64
	if total > freeAll {
		used = total - freeAll
	}
	var pct float64
	if total > 0 {
		pct = (float64(used) / float64(total)) * 100.0
	}
	const giB = 1024.0 * 1024.0 * 1024.0
	return DiskStats{
		Path:        path,
		TotalGiB:    float64(total) / giB,
		FreeGiB:     float64(freeAvail) / giB,
		UsedGiB:     float64(used) / giB,
		UsedPercent: pct,
	}, nil
}

// RenderBar creates a fixed-width ASCII gauge bar safe for monospace/Telegram HTML.
func RenderBar(percent float64, width int) string {
	if width <= 0 {
		width = 10
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := int((percent / 100.0) * float64(width))
	if filled > width {
		filled = width
	}
	return strings.Repeat("#", filled) + strings.Repeat("-", width-filled)
}

// FormatDuration formats uptime concisely (e.g. "3d 04h 12m").
func FormatDuration(d time.Duration) string {
	totalMin := int(d.Minutes())
	days := totalMin / (60 * 24)
	hours := (totalMin % (60 * 24)) / 60
	mins := totalMin % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}
