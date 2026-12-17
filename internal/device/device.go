// Package device is the Android/Termux bridge abstraction. It capability-
// detects what this PRoot environment actually exposes (thermal zones,
// /proc/meminfo, termux-* binaries, adb server) and reports structured
// unavailable states instead of inventing data (EXPANDED_SPEC §0).
package device

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Bridge abstracts device telemetry + actions.
type Bridge struct {
	caps map[string]bool
}

// New probes capabilities at boot.
func New() *Bridge {
	b := &Bridge{caps: map[string]bool{}}
	b.caps["thermal_zones"] = len(glob("/sys/class/thermal/thermal_zone*/temp")) > 0
	b.caps["meminfo"] = fileExists("/proc/meminfo")
	b.caps["uptime"] = fileExists("/proc/uptime")
	b.caps["battery_sysfs"] = len(glob("/sys/class/power_supply/*/capacity")) > 0
	b.caps["termux_api"] = lookBin("termux-battery-status") != ""
	b.caps["adb_server"] = probeADB()
	b.caps["statfs"] = true
	return b
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func glob(pat string) []string {
	m, _ := filepath.Glob(pat)
	return m
}

func lookBin(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

func probeADB() bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:5037", time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	// adb protocol: 4-hex length + "host:version"
	payload := "host:version"
	_, _ = fmt.Fprintf(conn, "%04x%s", len(payload), payload)
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return false
	}
	n, err := strconv.ParseInt(string(hdr[:]), 16, 32)
	if err != nil || n <= 0 || n > 64 {
		return false
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return false
	}
	return strings.HasPrefix(string(buf), "00")
}

// Capabilities returns the capability map (JSON-serializable).
func (b *Bridge) Capabilities() map[string]bool {
	out := make(map[string]bool, len(b.caps))
	for k, v := range b.caps {
		out[k] = v
	}
	return out
}

// ReadThermal returns plausibility-filtered zone temps (millidegrees→°C).
// Zones reading stub values (0, tiny) are dropped — see EXPANDED_SPEC §0.
func ReadThermal() (zones map[string]float64, maxC float64, ok bool) {
	zones = map[string]float64{}
	for _, p := range glob("/sys/class/thermal/thermal_zone*/temp") {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if err != nil {
			continue
		}
		c := v / 1000.0
		if c < 20 || c > 120 { // stub/implausible values rejected
			continue
		}
		name := filepath.Base(filepath.Dir(p))
		rounded := round1(c)
		zones[name] = rounded
		// The returned max must be consistent with the rounded zone values
		// callers/tests compare against; using the raw value here made a
		// 61.06 raw max look smaller than its own 61.1 rounded zone.
		if rounded > maxC {
			maxC = rounded
		}
	}
	return zones, maxC, len(zones) > 0
}

func round1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }

// ReadMem parses /proc/meminfo into used/total/available MB.
func ReadMem(totalMB, freeMB, availMB *int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		var kb int64
		var key string
		if _, err := fmt.Sscanf(line, "%s %d", &key, &kb); err != nil {
			continue
		}
		switch key {
		case "MemTotal:":
			*totalMB = kb / 1024
		case "MemFree:":
			*freeMB = kb / 1024
		case "MemAvailable:":
			*availMB = kb / 1024
		}
	}
}

// ReadUptimeSeconds reads /proc/uptime when readable.
func ReadUptimeSeconds() (float64, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	var f float64
	if _, err := fmt.Sscanf(string(b), "%f", &f); err != nil {
		return 0, false
	}
	return f, true
}

// ReadBattery prefers sysfs, then termux-battery-status. Returns known=false
// when neither exists (the common PRoot case) — never fabricated.
func (b *Bridge) ReadBattery(ctx context.Context) (pct int, charging bool, known bool) {
	for _, p := range glob("/sys/class/power_supply/*/capacity") {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if v, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			st := "unknown"
			base := filepath.Dir(p)
			if sb, err := os.ReadFile(filepath.Join(base, "status")); err == nil {
				st = strings.TrimSpace(string(sb))
			}
			return v, strings.EqualFold(st, "charging") || strings.EqualFold(st, "full"), true
		}
	}
	if b.caps["termux_api"] {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(cctx, "termux-battery-status").Output()
		if err == nil {
			var v struct {
				Percentage int    `json:"percentage"`
				Status     string `json:"status"`
			}
			if json.Unmarshal(out, &v) == nil {
				return v.Percentage, strings.EqualFold(v.Status, "CHARGING") || strings.EqualFold(v.Status, "FULL"), true
			}
		}
	}
	return -1, false, false
}

// Storage reports total/free bytes for a path via statfs.
func Storage(path string) (total, free uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	return st.Blocks * uint64(st.Bsize), st.Bfree * uint64(st.Bsize), nil
}

// TelemetrySnapshot is the JSON shape served to the UI / router.
type TelemetrySnapshot struct {
	ThermalZones map[string]float64 `json:"thermal_zones"`
	ThermalMaxC  float64            `json:"thermal_max_c"`
	HasThermal   bool               `json:"has_thermal"`
	MemTotalMB   int64              `json:"mem_total_mb"`
	MemFreeMB    int64              `json:"mem_free_mb"`
	MemAvailMB   int64              `json:"mem_avail_mb"`
	BatteryPct   int                `json:"battery_pct"` // -1 = unknown
	BatteryKnown bool               `json:"battery_known"`
	Charging     bool               `json:"charging"`
	UptimeSec    float64            `json:"uptime_sec"`
	UptimeKnown  bool               `json:"uptime_known"`
	StorageTotal uint64             `json:"storage_total_bytes"`
	StorageFree  uint64             `json:"storage_free_bytes"`
	Capabilities map[string]bool    `json:"capabilities"`
	CPUs         int                `json:"cpus"`
	LoadKnown    bool               `json:"load_known"` // loadavg hidden under proot here
}

// Snapshot gathers a full telemetry reading.
func (b *Bridge) Snapshot(ctx context.Context, dataDir string) TelemetrySnapshot {
	zones, maxC, ok := ReadThermal()
	var total, free, avail int64
	ReadMem(&total, &free, &avail)
	pct, charging, bKnown := b.ReadBattery(ctx)
	up, upKnown := ReadUptimeSeconds()
	st, sf, _ := Storage(dataDir)
	return TelemetrySnapshot{
		ThermalZones: zones, ThermalMaxC: maxC, HasThermal: ok,
		MemTotalMB: total, MemFreeMB: free, MemAvailMB: avail,
		BatteryPct: pct, BatteryKnown: bKnown, Charging: charging,
		UptimeSec: up, UptimeKnown: upKnown,
		StorageTotal: st, StorageFree: sf,
		Capabilities: b.Capabilities(),
		CPUs:         osCPUCount(),
		LoadKnown:    fileExists("/proc/loadavg"),
	}
}

func osCPUCount() int {
	// Avoid runtime import churn issues in minimal builds; /proc/cpuinfo count.
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "processor") {
			n++
		}
	}
	return n
}

// Action runs a device action when capability exists, else returns a
// structured capability_unavailable error.
func (b *Bridge) Action(ctx context.Context, action string, arg string) (string, error) {
	switch action {
	case "notify":
		if p := lookBin("termux-notification"); p != "" {
			out, err := exec.CommandContext(ctx, p, "-t", "cognos", "-c", arg).CombinedOutput()
			return string(out), err
		}
		return "", fmt.Errorf("capability_unavailable: termux-notification not found (install Termux:API)")
	case "clipboard_write":
		if p := lookBin("termux-clipboard-set"); p != "" {
			c := exec.CommandContext(ctx, p, arg)
			c.Stdin = strings.NewReader(arg)
			out, err := c.CombinedOutput()
			return string(out), err
		}
		return "", fmt.Errorf("capability_unavailable: termux-clipboard-set not found")
	case "clipboard_read":
		if p := lookBin("termux-clipboard-get"); p != "" {
			out, err := exec.CommandContext(ctx, p).Output()
			return string(out), err
		}
		return "", fmt.Errorf("capability_unavailable: termux-clipboard-get not found")
	case "open_url":
		if p := lookBin("termux-open-url"); p != "" {
			out, err := exec.CommandContext(ctx, p, arg).CombinedOutput()
			return string(out), err
		}
		if b.caps["adb_server"] {
			// Route through the ADB server: host:transport + shell am start.
			out, err := b.adbShell(ctx, fmt.Sprintf("am start -a android.intent.action.VIEW -d %s", shellQuote(arg)))
			if err != nil {
				return "", fmt.Errorf("capability_unavailable: adb open_url failed: %v", err)
			}
			return out, nil
		}
		return "", fmt.Errorf("capability_unavailable: no URL opener bridge (install Termux:API)")
	case "adb_shell":
		if !b.caps["adb_server"] {
			return "", fmt.Errorf("capability_unavailable: no adb server on 127.0.0.1:5037")
		}
		return b.adbShell(ctx, arg)
	default:
		return "", fmt.Errorf("unknown action %q", action)
	}
}

// adbShell runs one shell command through the local adb server using the
// wire protocol (host:transport-any → shell:<cmd>). Only called when a real
// adb server answered the probe — never assumed.
func (b *Bridge) adbShell(ctx context.Context, cmd string) (string, error) {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:5037", 3*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	writeMsg := func(s string) error {
		_, err := fmt.Fprintf(conn, "%04x%s", len(s), s)
		return err
	}
	readStatus := func() (string, error) {
		var hdr [4]byte
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return "", err
		}
		return string(hdr[:]), nil
	}
	if err := writeMsg("host:transport-any"); err != nil {
		return "", err
	}
	st, err := readStatus()
	if err != nil {
		return "", err
	}
	if st != "OKAY" {
		return "", fmt.Errorf("adb transport: %s", st)
	}
	if err := writeMsg("shell:" + cmd); err != nil {
		return "", err
	}
	st, err = readStatus()
	if err != nil {
		return "", err
	}
	if st != "OKAY" {
		return "", fmt.Errorf("adb shell: %s", st)
	}
	out, err := io.ReadAll(io.LimitReader(conn, 64*1024))
	return string(out), err
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
