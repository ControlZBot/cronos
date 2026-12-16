package device

import (
	"context"
	"testing"
)

func TestThermalFilter(t *testing.T) {
	zones, maxC, ok := ReadThermal()
	// On real hardware zones exist; in CI sandboxes they may not — either way
	// every returned value must be plausible and max consistent.
	for name, c := range zones {
		if c < 20 || c > 120 {
			t.Errorf("implausible zone %s=%v", name, c)
		}
		if c > maxC {
			t.Errorf("max %v < zone %s=%v", maxC, name, c)
		}
	}
	if ok && len(zones) == 0 {
		t.Fatal("ok=true but no zones")
	}
	if !ok && maxC != 0 {
		t.Fatalf("max=%v with ok=false", maxC)
	}
}

func TestCapabilitiesHonest(t *testing.T) {
	b := New()
	caps := b.Capabilities()
	for _, k := range []string{"thermal_zones", "meminfo", "termux_api", "adb_server", "battery_sysfs"} {
		v, present := caps[k]
		if !present {
			t.Fatalf("capability %q missing from report", k)
		}
		_ = v
	}
	// Battery must never be fabricated when no bridge exists.
	pct, _, known := b.ReadBattery(context.Background())
	if !known && pct != -1 {
		t.Fatalf("unknown battery must be -1, got %d", pct)
	}
	// Device action without bridge ⇒ structured unavailable, not fake success.
	b2 := &Bridge{caps: map[string]bool{}}
	out, err := b2.Action(context.Background(), "notify", "hi")
	if out != "" {
		t.Fatalf("unavailable action returned output %q", out)
	}
	if err == nil {
		t.Fatal("unavailable action must error")
	}
}
