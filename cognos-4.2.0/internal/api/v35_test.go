package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cognos/internal/store"
)

// ---------- today digest ----------

func TestTodayDigestHonest(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = srv
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/today", nil)
	if code != 200 {
		t.Fatalf("today: %d %v", code, b)
	}
	for _, key := range []string{"now", "calendar", "inbox", "device_notifications", "jobs", "memory", "readiness", "suggestions"} {
		if _, ok := b[key]; !ok {
			t.Fatalf("today missing section %q: %v", key, b)
		}
	}
	cal, _ := b["calendar"].(map[string]any)
	if cal == nil || cal["status"] != "unavailable" {
		t.Fatalf("calendar must be honestly unavailable without bridge: %v", b["calendar"])
	}
	if s, _ := cal["reason"].(string); !strings.Contains(s, "unreachable") {
		t.Fatalf("calendar reason should explain bridge: %v", cal)
	}
	// auth gate
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/today", "", nil)
	if code != 401 {
		t.Fatalf("today without token = %d, want 401", code)
	}
}

// ---------- integrations status ----------

func TestIntegrationsShape(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/integrations", nil)
	if code != 200 {
		t.Fatalf("integrations: %d %v", code, b)
	}
	items, _ := b["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("integrations empty: %v", b)
	}
	want := map[string]bool{"android_bridge": false, "device_signals": false, "providers": false, "local_model": false, "mcp": false, "skills": false}
	valid := map[string]bool{"ok": true, "degraded": true, "unknown": true, "not_configured": true}
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		id, _ := m["id"].(string)
		if _, ok := want[id]; ok {
			want[id] = true
		}
		if st, _ := m["status"].(string); !valid[st] {
			t.Fatalf("bad status %q on %s", st, id)
		}
		if _, hasKey := m["api_key"]; hasKey {
			// integrations entries are status objects; must never carry keys
			t.Fatalf("integration %s leaked api_key field", id)
		}
	}
	for id, seen := range want {
		if !seen {
			t.Fatalf("integrations missing %q in %v", id, b)
		}
	}
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/integrations", "", nil)
	if code != 401 {
		t.Fatalf("integrations without token = %d, want 401", code)
	}
}

// ---------- memory timeline + source ----------

func TestMemoryTimelineAndSource(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	// seed one fact directly
	rel, _, err := db.UpsertRelation("canary-subject", "prefers", "canary-object", "person", 0.9, 0, "test")
	if err != nil || rel == nil {
		t.Fatalf("seed fact: %v", err)
	}
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/timeline?kind=fact&limit=10", nil)
	if code != 200 {
		t.Fatalf("timeline: %d %v", code, b)
	}
	items, _ := b["items"].([]any)
	foundFact := false
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		if m["kind"] == "fact" && int64(m["id"].(float64)) == rel.ID {
			foundFact = true
		}
	}
	if !foundFact {
		t.Fatalf("timeline missing seeded fact: %v", b)
	}
	// source drawer
	code, b = doJSON(t, ts, tok, "GET", "/api/v1/memory/source?type=fact&id="+jsonInt(rel.ID), nil)
	if code != 200 {
		t.Fatalf("source: %d %v", code, b)
	}
	fact, _ := b["fact"].(map[string]any)
	if fact == nil || fact["subject"] != "canary-subject" || fact["object"] != "canary-object" {
		t.Fatalf("source fact wrong: %v", b)
	}
	// bad params
	code, _ = doJSON(t, ts, tok, "GET", "/api/v1/memory/source?type=fact", nil)
	if code != 400 {
		t.Fatalf("source without id = %d, want 400", code)
	}
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/memory/timeline", "", nil)
	if code != 401 {
		t.Fatalf("timeline without token = %d, want 401", code)
	}
}

func jsonInt(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

// ---------- capture controls: pause + mutes ----------

func TestCapturePauseAndMutes(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)
	push := func(pkg string) (int, []byte) {
		return doReq(t, "POST", ts.URL+"/api/v1/device/notifications", "", strings.NewReader(
			`{"package":"`+pkg+`","title":"T","text":"body","post_time_ms":1700000000000}`))
	}
	code, b := push("com.alpha")
	if code != 200 || !strings.Contains(string(b), `"stored":true`) {
		t.Fatalf("first push should store: %d %s", code, b)
	}
	// pause capture
	code, b2 := doJSON(t, ts, tok, "POST", "/api/v1/memory/capture", map[string]any{"paused": true})
	if code != 200 || b2["paused"] != true {
		t.Fatalf("pause: %d %v", code, b2)
	}
	code, b = push("com.alpha")
	if code != 200 || !strings.Contains(string(b), `"stored":false`) || !strings.Contains(string(b), `"paused":true`) {
		t.Fatalf("paused push must store nothing and say so: %d %s", code, b)
	}
	// resume + mute the package
	code, _ = doJSON(t, ts, tok, "POST", "/api/v1/memory/capture", map[string]any{"paused": false, "mutes": []string{"com.alpha"}})
	if code != 200 {
		t.Fatalf("resume+mute: %d", code)
	}
	code, b = push("com.alpha")
	if code != 200 || !strings.Contains(string(b), `"stored":false`) {
		t.Fatalf("muted push must store nothing: %d %s", code, b)
	}
	code, b = push("com.beta")
	if code != 200 || !strings.Contains(string(b), `"stored":true`) {
		t.Fatalf("unmuted push should store: %d %s", code, b)
	}
	// forget com.alpha (1 stored row) - com.beta survives
	code, fb := doJSON(t, ts, tok, "POST", "/api/v1/memory/forget", map[string]any{"package": "com.alpha"})
	if code != 200 {
		t.Fatalf("forget: %d %v", code, fb)
	}
	if n, _ := fb["deleted"].(float64); n != 1 {
		t.Fatalf("forget deleted = %v, want 1 (%v)", fb["deleted"], fb)
	}
	code, lb := doReq(t, "GET", ts.URL+"/api/v1/device/notifications/list", tok, nil)
	if code != 200 || strings.Contains(string(lb), "com.alpha") || !strings.Contains(string(lb), "com.beta") {
		t.Fatalf("after forget list wrong: %d %s", code, lb)
	}
}

// ---------- fact correction lineage ----------

func TestFactCorrectionLineage(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)
	code, b := doReq(t, "POST", ts.URL+"/api/v1/graph/relations", tok, strings.NewReader(
		`{"subject":"correction-subj","predicate":"lives_in","object":"Oldtown","confidence":0.9}`))
	if code != 200 && code != 201 {
		t.Fatalf("create fact: %d %s", code, b)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(b, &created)
	if created.ID == 0 {
		t.Fatalf("create fact id missing: %s", b)
	}
	code, pb := doReq(t, "PATCH", ts.URL+"/api/v1/graph/relations/"+jsonInt(created.ID), tok, strings.NewReader(
		`{"object":"Newtown"}`))
	if code != 200 {
		t.Fatalf("correct: %d %s", code, pb)
	}
	var patched map[string]any
	_ = json.Unmarshal(pb, &patched)
	newIDF, _ := patched["id"].(float64)
	if int64(newIDF) == 0 || int64(newIDF) == created.ID {
		t.Fatalf("correction should create a new row id: %s", pb)
	}
	code, sb := doJSON(t, ts, tok, "GET", "/api/v1/memory/source?type=fact&id="+jsonInt(created.ID), nil)
	if code != 200 {
		t.Fatalf("old source: %d %v", code, sb)
	}
	old, _ := sb["fact"].(map[string]any)
	if inv, _ := old["invalidated_at"].(string); inv == "" {
		t.Fatalf("old fact should be invalidated after correction: %v", old)
	}
	code, sb = doJSON(t, ts, tok, "GET", "/api/v1/memory/source?type=fact&id="+jsonInt(int64(newIDF)), nil)
	if code != 200 {
		t.Fatalf("new source: %d %v", code, sb)
	}
	nw, _ := sb["fact"].(map[string]any)
	if nw["object"] != "Newtown" {
		t.Fatalf("corrected fact object wrong: %v", nw)
	}
	if prov, _ := nw["provenance"].(string); !strings.Contains(prov, "corrected_from_") {
		t.Fatalf("corrected fact provenance should link to old id: %v", nw)
	}
}

// ---------- recall feedback ----------

func TestMemoryFeedback(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/memory/feedback", map[string]any{"kind": "fact", "target_id": 42, "verdict": 1})
	if code != 200 || b["up"] != float64(1) {
		t.Fatalf("feedback up: %d %v", code, b)
	}
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/memory/feedback", map[string]any{"kind": "fact", "target_id": 42, "verdict": -1})
	if code != 200 || b["down"] != float64(1) {
		t.Fatalf("feedback down: %d %v", code, b)
	}
	code, _ = doJSON(t, ts, tok, "POST", "/api/v1/memory/feedback", map[string]any{"kind": "fact", "target_id": 42, "verdict": 0})
	if code != 400 {
		t.Fatalf("verdict 0 = %d, want 400", code)
	}
}

// ---------- notification actions ----------

func TestNotificationActions(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	nid, err := db.AddNotification("Probe title", "probe body text", "info")
	if err != nil {
		t.Fatal(err)
	}
	// snooze creates a real reminder job
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/notifications/action", map[string]any{"kind": "notification", "id": nid, "action": "snooze"})
	if code != 200 {
		t.Fatalf("snooze: %d %v", code, b)
	}
	if _, ok := b["job_id"]; !ok {
		t.Fatalf("snooze should return job_id: %v", b)
	}
	jobs, _ := db.ListJobs()
	found := false
	for _, j := range jobs {
		if j.Action == "notify" && j.ScheduleKind == "once" {
			found = true
		}
	}
	if !found {
		t.Fatalf("snooze job not persisted: %v", jobs)
	}
	if n, _ := db.UnreadNotificationCount(); n != 0 {
		t.Fatalf("unread after snooze = %d, want 0", n)
	}
	// device notification + mute_app
	if _, err := db.RecordDeviceNotification("com.noisy", "Promo", "sale ends soon", time.Now(), false); err != nil {
		t.Fatal(err)
	}
	devs, _ := db.ListDeviceNotifications(5)
	if len(devs) == 0 {
		t.Fatal("no device notif seeded")
	}
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/notifications/action", map[string]any{"kind": "device_notification", "id": devs[0].ID, "action": "mute_app"})
	if code != 200 {
		t.Fatalf("mute_app: %d %v", code, b)
	}
	if !db.IsPackageMuted("com.noisy") {
		t.Fatal("mute_app did not persist daemon-side mute")
	}
	// calendar via dead bridge must fail honestly (never fake success)
	code, _ = doReq(t, "POST", ts.URL+"/api/v1/notifications/action", tok, strings.NewReader(
		`{"kind":"notification","id":`+jsonInt(nid)+`,"action":"calendar"}`))
	if code == 200 {
		t.Fatalf("calendar without bridge must not report success, got %d", code)
	}
	// auth gate
	code, _ = doReq(t, "POST", ts.URL+"/api/v1/notifications/action", "", strings.NewReader(`{"kind":"notification","id":1,"action":"done"}`))
	if code != 401 {
		t.Fatalf("action without token = %d, want 401", code)
	}
}

var _ = time.Now
var _ store.DeviceSignals
