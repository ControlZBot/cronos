package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cognos/internal/agent"
	"cognos/internal/store"
)

// ---------- device signals freshness ----------

func TestDeviceSignalsFreshness(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/vault.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Nothing yet → zero + not fresh.
	sig, err := db.LatestDeviceSignals()
	if err != nil {
		t.Fatal(err)
	}
	if !sig.UpdatedAt.IsZero() {
		t.Fatalf("expected zero signals, got %+v", sig)
	}

	// Record a fresh reading.
	now := time.Now()
	if err := db.RecordDeviceSignals(store.DeviceSignals{
		ScreenOn: true, Charging: false, BatteryPct: 63,
	}); err != nil {
		t.Fatal(err)
	}
	sig, _ = db.LatestDeviceSignals()
	if !sig.ScreenOn || sig.BatteryPct != 63 || sig.UpdatedAt.IsZero() {
		t.Fatalf("round trip wrong: %+v", sig)
	}
	if time.Since(sig.UpdatedAt) > time.Minute {
		t.Fatalf("updated_at not stamped: %v", sig.UpdatedAt)
	}

	// Battery clamping.
	_ = db.RecordDeviceSignals(store.DeviceSignals{BatteryPct: 250})
	sig, _ = db.LatestDeviceSignals()
	if sig.BatteryPct != 100 {
		t.Fatalf("battery not clamped: %d", sig.BatteryPct)
	}
	_ = now
}

// ---------- device notification ingest (mute + cap) ----------

func TestDeviceNotificationIngest(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/vault.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stored, err := db.RecordDeviceNotification("com.whatsapp", "Ali", "hi there", time.Now(), false)
	if err != nil || !stored {
		t.Fatalf("store: stored=%v err=%v", stored, err)
	}
	stored, err = db.RecordDeviceNotification("com.bank", "OTP", "123456", time.Now(), true)
	if err != nil {
		t.Fatal(err)
	}
	if stored {
		t.Fatal("muted notification was stored")
	}
	rows, err := db.ListDeviceNotifications(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Pkg != "com.whatsapp" {
		t.Fatalf("list wrong: %+v", rows)
	}
}

// ---------- merged notification_history tool ----------

func TestNotificationHistoryMerged(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/vault.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// cognos-sent inbox row.
	if _, err := db.AddNotification("task done", "backup finished", "job"); err != nil {
		t.Fatal(err)
	}
	// device row (newer by a couple of minutes so ordering is unambiguous).
	_, _ = db.RecordDeviceNotification("com.whatsapp", "Ali", "are you up?", time.Now().Add(2*time.Minute), false)

	tools := &agent.Tools{DB: db}
	res, err := tools.Run(context.Background(), "notification_history", map[string]any{"limit": 20})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "com.whatsapp") {
		t.Fatalf("device notification missing from history:\n%s", res.Output)
	}
	if !strings.Contains(res.Output, "task done") {
		t.Fatalf("cognos notification missing from history:\n%s", res.Output)
	}
	// Newest (device) first.
	di := strings.Index(res.Output, "com.whatsapp")
	ci := strings.Index(res.Output, "task done")
	if di < 0 || ci < 0 || di > ci {
		t.Fatalf("history not newest-first:\n%s", res.Output)
	}
}

// ---------- endpoints (loopback harness) ----------

func TestDeviceEndpoints(t *testing.T) {
	ts, tok := newTestServer(t)

	// Push signals (no auth — loopback push, same as bridge).
	code, b := doReq(t, "POST", ts.URL+"/api/v1/device/events", "", strings.NewReader(
		`{"screen_on":true,"charging":false,"battery_pct":71}`))
	if code != 200 {
		t.Fatalf("events push: %d %s", code, b)
	}

	// Signals read back (auth).
	code, b = doReq(t, "GET", ts.URL+"/api/v1/device/signals", tok, nil)
	if code != 200 {
		t.Fatalf("signals: %d %s", code, b)
	}
	var sig map[string]any
	if err := json.Unmarshal([]byte(b), &sig); err != nil {
		t.Fatal(err)
	}
	if sig["known"] != true || sig["frequent"] == nil && sig["fresh"] != true {
		t.Fatalf("signals shape wrong: %v", sig)
	}
	if sig["battery_pct"] != float64(71) {
		t.Fatalf("battery wrong: %v", sig)
	}

	// Notification push (loopback) → stored + listed.
	code, b = doReq(t, "POST", ts.URL+"/api/v1/device/notifications", "", strings.NewReader(
		`{"package":"com.whatsapp","title":"Ali","text":"ping","post_time_ms":1700000000000}`))
	if code != 200 {
		t.Fatalf("notif push: %d %s", code, b)
	}
	code, b = doReq(t, "GET", ts.URL+"/api/v1/device/notifications/list", tok, nil)
	if code != 200 || !strings.Contains(string(b), "com.whatsapp") {
		t.Fatalf("notif list: %d %s", code, b)
	}

	// Eco endpoint carries signals block.
	code, b = doReq(t, "GET", ts.URL+"/api/v1/eco", tok, nil)
	if code != 200 {
		t.Fatalf("eco: %d %s", code, b)
	}
	var eco map[string]any
	if err := json.Unmarshal([]byte(b), &eco); err != nil {
		t.Fatal(err)
	}
	sg, ok := eco["signals"].(map[string]any)
	if !ok {
		t.Fatalf("eco.signals missing: %v", eco)
	}
	if sg["present"] != true {
		t.Fatalf("eco.signals.present wrong: %v", sg)
	}
}
