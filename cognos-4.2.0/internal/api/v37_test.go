package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// ---------- Stage 1: signal scoring ----------

func TestSignalScoringDeterministic(t *testing.T) {
	now := time.Now()
	hot := signalInput{Kind: "notification", NotifKind: "error", At: now.Add(-time.Minute), Repeat: 5, AwayWindow: true}
	cold := signalInput{Kind: "notification", NotifKind: "info", At: now.Add(-48 * time.Hour), Read: true, Handled: true}
	a := scoreSignal(hot, nil, now, false)
	b := scoreSignal(hot, nil, now, false)
	if a.Score != b.Score || a.Band != b.Band ||
		strings.Join(a.Reasons, ",") != strings.Join(b.Reasons, ",") {
		t.Fatalf("scoring must be deterministic: %+v vs %+v", a, b)
	}
	if a.Band != "now" {
		t.Fatalf("hot error item must be band now, got %+v", a)
	}
	c := scoreSignal(cold, nil, now, false)
	if c.Band != "later" || c.Score > a.Score {
		t.Fatalf("cold handled item must rank last: %+v", c)
	}
	// Quiet hours batch non-urgent items.
	q := signalInput{Kind: "device_notification", Pkg: "com.chat", At: now.Add(-time.Minute), Repeat: 3}
	qs := scoreSignal(q, nil, now, true)
	if qs.Band != "quiet" || !containsStr(qs.Reasons, "quiet_hours") {
		t.Fatalf("quiet hours must batch to quiet band: %+v", qs)
	}
	// Needs-attention stays visible (soon) even in quiet hours.
	qa := signalInput{Kind: "notification", NotifKind: "error", At: now.Add(-time.Minute)}
	qas := scoreSignal(qa, nil, now, true)
	if qas.Band != "soon" {
		t.Fatalf("needs_attention must stay soon in quiet hours, got %+v", qas)
	}
	// Muted package tanks the score.
	m := signalInput{Kind: "device_notification", Pkg: "com.ads", At: now, MutedPkg: true}
	if ms := scoreSignal(m, nil, now, false); ms.Score >= 40 {
		t.Fatalf("muted package must score low, got %+v", ms)
	}
}

func TestSignalFeedbackChangesBands(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	// Seed a device notification from a noisy package.
	if _, err := db.RecordDeviceNotification("com.noisy", "Your ride is here", "driver arrived", time.Now(), false); err != nil {
		t.Fatal(err)
	}
	// Mark unimportant twice via the action endpoint.
	devs, _ := db.ListDeviceNotifications(5)
	if len(devs) == 0 {
		t.Fatal("seed failed")
	}
	id := devs[0].ID
	for i := 0; i < 2; i++ {
		code, b := doJSON(t, ts, tok, "POST", "/api/v1/notifications/action", map[string]any{
			"kind": "device_notification", "id": id, "action": "unimportant",
		})
		if code != 200 {
			t.Fatalf("unimportant action: %d %v", code, b)
		}
	}
	_, _, _, counts := srv.signalPayload("")
	if counts["now"] > 2 {
		t.Fatalf("demoted package should not flood now band: %v", counts)
	}
	// Direct rule effect: a fresh item from the same pkg scores lower
	// than an identical item with no rule.
	rules := srv.signalRules()
	rule := rules["pkg:com.noisy"]
	now := time.Now()
	in := signalInput{Kind: "device_notification", Pkg: "com.noisy", At: now}
	withRule := scoreSignal(in, &rule, now, false)
	without := scoreSignal(in, nil, now, false)
	if withRule.Score >= without.Score {
		t.Fatalf("unimportant feedback must lower score: rule=%+v plain=%+v", withRule, without)
	}
	if !containsStr(withRule.Reasons, "you_marked_similar_unimportant") {
		t.Fatalf("reason must explain demotion: %+v", withRule)
	}
	// Reset endpoint clears rules.
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/notifications/signal/feedback", map[string]any{"reset": true})
	if code != 200 || b["reset"] != true {
		t.Fatalf("reset: %d %v", code, b)
	}
	if len(srv.signalRules()) != 0 {
		t.Fatal("rules must be cleared after reset")
	}
}

func TestSignalGroupingAndFilter(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	now := time.Now()
	for i := 0; i < 3; i++ {
		_, _ = db.RecordDeviceNotification("com.chat", "Group chat", "hello", now.Add(-time.Duration(i)*time.Minute), false)
	}
	_, _ = db.RecordDeviceNotification("com.bank", "Statement ready", "monthly", now.Add(-time.Hour), false)
	_, device, groups, _ := srv.signalPayload("")
	if len(device) != 4 {
		t.Fatalf("expected 4 device items, got %d", len(device))
	}
	dg, _ := groups["device_notification"].([]map[string]any)
	found := false
	for _, g := range dg {
		if g["key"] == "com.chat" && g["count"].(int) == 3 {
			found = true
			sum, _ := g["summary"].(string)
			if !strings.Contains(sum, "3 from com.chat") {
				t.Fatalf("group summary must be extractive: %q", sum)
			}
		}
	}
	if !found {
		t.Fatalf("com.chat group of 3 missing: %v", dg)
	}
	// Band filter endpoint.
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/notifications/signal?band=now", nil)
	if code != 200 {
		t.Fatalf("signal endpoint: %d %v", code, b)
	}
	// Auth gate.
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/notifications/signal", "", nil)
	if code != 401 {
		t.Fatalf("signal without token = %d, want 401", code)
	}
}

// ---------- Stage 2: nudges + context ----------

func TestNudgeDedupeAndDismiss(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	// Seed entity + fact mentioning Ali.
	if _, err := db.EnsureEntity("person", "Ali"); err != nil {
		t.Fatal(err)
	}
	rel, _, err := db.UpsertRelation("Ali", "open_task", "send visa scan", "person", 0.9, 0, "test")
	if err != nil || rel == nil {
		t.Fatalf("seed fact: %v", err)
	}
	_ = rel
	// Trigger twice in one day: exactly one nudge.
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "can you send the scan?"})
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "still waiting on the scan"})
	rows, err := db.ListMemoryNudges(10, true)
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected exactly 1 deduped nudge, got %d (%v)", len(rows), err)
	}
	n := rows[0]
	if !strings.Contains(n.Reason, "Ali") {
		t.Fatalf("nudge reason must name the entity: %q", n.Reason)
	}
	// Dismiss, then re-trigger: suppressed.
	if err := db.DismissMemoryNudge(n.ID); err != nil {
		t.Fatal(err)
	}
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "scan please"})
	rows, _ = db.ListMemoryNudges(10, true)
	if len(rows) != 1 {
		t.Fatalf("dismissed nudge must suppress re-nudge, got %d", len(rows))
	}
	// Endpoint list + auth gate.
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/nudges", nil)
	if code != 200 || b["count"].(float64) != 0 {
		t.Fatalf("live nudges endpoint must exclude dismissed: %d %v", code, b)
	}
	code, b = doJSON(t, ts, tok, "GET", "/api/v1/memory/nudges?include_dismissed=1", nil)
	if code != 200 || b["count"].(float64) != 1 {
		t.Fatalf("include_dismissed must show the row: %d %v", code, b)
	}
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/memory/nudges", "", nil)
	if code != 401 {
		t.Fatalf("nudges without token = %d, want 401", code)
	}
}

func TestNudgeSuppressedWhenPausedAndMuted(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	_, _ = db.EnsureEntity("person", "Zainab")
	_, _, _ = db.UpsertRelation("Zainab", "prefers", "morning briefs", "person", 0.9, 0, "test")
	// Paused capture: no nudge.
	_ = db.SetDeviceCapturePaused(true)
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Zainab", Text: "morning?"})
	rows, _ := db.ListMemoryNudges(10, true)
	if len(rows) != 0 {
		t.Fatalf("paused capture must not nudge, got %d", len(rows))
	}
	_ = db.SetDeviceCapturePaused(false)
	// Muted package: ingest stores nothing, so no trigger fires there;
	// direct trigger with muted pkg text still dedupes/health-checks
	// via pause only. Verify ingest-level mute instead:
	_ = db.SetTimedMute("com.muted", time.Now().Add(time.Hour))
	if !db.IsPackageMuted("com.muted") {
		t.Fatal("timed mute must report muted")
	}
	stored, _ := db.RecordDeviceNotification("com.muted", "Zainab hi", "x", time.Now(), true)
	if stored {
		t.Fatal("muted ingest must not store")
	}
}

func TestContextBriefEndpoint(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	_, _ = db.EnsureEntity("person", "Maya")
	_, _, _ = db.UpsertRelation("Maya", "located_at", "Dubai", "person", 0.9, 0, "test")
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/context?q=Maya", nil)
	if code != 200 {
		t.Fatalf("context: %d %v", code, b)
	}
	counts, _ := b["counts"].(map[string]any)
	if counts["facts"].(float64) < 1 {
		t.Fatalf("context must include the Maya fact: %v", b)
	}
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/memory/context?q=Maya", "", nil)
	if code != 401 {
		t.Fatalf("context without token = %d, want 401", code)
	}
}

// ---------- Stage 4: timed mutes/pauses + receipts ----------

func TestTimedMuteExpiryAtIngest(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	// Timed mute 1h via capture endpoint.
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/memory/capture", map[string]any{
		"timed_mute": map[string]any{"package": "com.ads", "preset": "1h"},
	})
	if code != 200 {
		t.Fatalf("timed mute set: %d %v", code, b)
	}
	post := func(pkg string) bool {
		c, b := doReq(t, "POST", ts.URL+"/api/v1/device/notifications", "", strings.NewReader(
			`{"package":"`+pkg+`","title":"t","text":"x"}`))
		if c != 200 {
			t.Fatalf("ingest: %d %s", c, b)
		}
		var out struct {
			Stored bool `json:"stored"`
		}
		_ = json.Unmarshal([]byte(b), &out)
		return out.Stored
	}
	if post("com.ads") {
		t.Fatal("timed-muted package must not store")
	}
	if !post("com.ok") {
		t.Fatal("unmuted package must store")
	}
	// Expire the mute in the past: ingest must store again.
	_ = db.SetTimedMute("com.ads", time.Now().Add(-time.Minute))
	if db.IsPackageMuted("com.ads") {
		t.Fatal("expired timed mute must not mute")
	}
	if !post("com.ads") {
		t.Fatal("after expiry, package must store again")
	}
}

func TestTimedPauseAutoResume(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	// Pause in the past via direct store write (already expired).
	_ = db.SetDeviceCapturePaused(true)
	_ = db.SetDeviceCapturePausedUntil(time.Now().Add(-time.Minute))
	code, b := doReq(t, "POST", ts.URL+"/api/v1/device/notifications", "", strings.NewReader(
		`{"package":"com.x","title":"t","text":"x"}`))
	if code != 200 {
		t.Fatalf("ingest: %d %s", code, b)
	}
	var out struct {
		Stored bool `json:"stored"`
		Paused bool `json:"paused"`
	}
	_ = json.Unmarshal([]byte(b), &out)
	if !out.Stored || out.Paused {
		t.Fatalf("expired timed pause must auto-resume: %+v", out)
	}
	if db.DeviceCapturePaused() {
		t.Fatal("pause flag must be cleared after expiry")
	}
	// Privacy endpoint shape + auth.
	code2, b2 := doJSON(t, ts, tok, "GET", "/api/v1/memory/privacy?days=28", nil)
	if code2 != 200 {
		t.Fatalf("privacy: %d %v", code2, b2)
	}
	if _, ok := b2["counts"]; !ok {
		t.Fatalf("privacy must include counts: %v", b2)
	}
	code3, _ := doReq(t, "GET", ts.URL+"/api/v1/memory/privacy", "", nil)
	if code3 != 401 {
		t.Fatalf("privacy without token = %d, want 401", code3)
	}
}

func TestPreflightCountsMatch(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	old := time.Now().Add(-40 * 24 * time.Hour)
	_, _ = db.RecordDeviceNotification("com.old", "old", "x", old, false)
	_, _ = db.RecordDeviceNotification("com.old", "new", "x", time.Now(), false)
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/preflight?package=com.old&retention_days=30", nil)
	if code != 200 {
		t.Fatalf("preflight: %d %v", code, b)
	}
	forget, _ := b["forget"].(map[string]any)
	prune, _ := b["prune"].(map[string]any)
	if forget["device_notifications"].(float64) != 2 {
		t.Fatalf("forget preflight must count 2: %v", forget)
	}
	if prune["device_notifications"].(float64) != 1 {
		t.Fatalf("prune preflight must count 1 aged row: %v", prune)
	}
	// Actual prune deletes exactly the preflighted aged count.
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/memory/prune", map[string]any{"retention_days": 30})
	if code != 200 || b["device_deleted"].(float64) != 1 {
		t.Fatalf("prune actual must match preflight: %d %v", code, b)
	}
}

// ---------- Stage 3: ping allow-list ----------

func TestAssistantPingAllowList(t *testing.T) {
	ping := map[string]any{
		"assistant_role_held": true, "default_assistant_pkg": "com.cognos",
		"assist_test_last_result": "launched", "voice_component_enabled": true,
		"secret_field": "must-not-leak",
	}
	d := androidDetail(ping, true, false, 80, true, time.Now())
	if d["assistant_role_held"] != true || d["default_assistant_pkg"] != "com.cognos" {
		t.Fatalf("assistant fields must pass through: %v", d)
	}
	if _, bad := d["secret_field"]; bad {
		t.Fatal("non-allow-listed ping fields must never pass through")
	}
	// Unknown (absent) stays absent.
	d2 := androidDetail(map[string]any{"foreground": true}, true, false, 80, true, time.Time{})
	if _, ok := d2["assistant_role_held"]; ok {
		t.Fatal("absent assistant fields must stay absent (unknown)")
	}
}

// ---------- Stage 5: embedding detection + why-recall ----------

func TestEmbedDetectionNotConfigured(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	det := srv.embedDetection(true)
	if det.Status != "not_configured" {
		t.Fatalf("no providers => not_configured, got %+v", det)
	}
	if det.RuntimePresent {
		t.Fatal("no runtime in test env must report absent")
	}
}

func TestWhyRecallParsesTrace(t *testing.T) {
	ctx := context.Background()
	_ = ctx
	trace := `{"recall_mode":"hybrid","rag_hits":[{"chunk_id":7,"score":0.031,"bm25_rank":2,"dense_rank":1,"preview":"x"}],"cross_chat_hits":[{"chunk_id":9,"score":0.01,"bm25_rank":5}]}`
	why := recallForChunk(trace, 7)
	if why == nil || why["bm25_rank"] != 2 || why["dense_rank"] != 1 || why["mode"] != "hybrid" {
		t.Fatalf("why-recall must surface recorded ranks: %v", why)
	}
	why9 := recallForChunk(trace, 9)
	if why9 == nil || why9["source"] != "cross_chat" {
		t.Fatalf("cross-chat hit must be found: %v", why9)
	}
	if recallForChunk(trace, 404) != nil {
		t.Fatal("absent chunk must yield nil (omitted), never invented")
	}
	if parseTraceRecall("{}") != nil {
		t.Fatal("empty trace must yield nil")
	}
	got := parseTraceRecall(trace)
	if got == nil || got["mode"] != "hybrid" {
		t.Fatalf("episode recall parse: %v", got)
	}
	// Episode source endpoint carries recall only when trace has it.
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	sess, err := db.CreateSession("t", "auto_hybrid")
	if err != nil {
		t.Fatal(err)
	}
	epID, err := db.AddEpisode(sess.ID, "assistant", "answer", "p", "m", 1, 1, 1, nil, trace)
	if err != nil {
		t.Fatal(err)
	}
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/source?type=episode&id="+itoa64(epID), nil)
	if code != 200 {
		t.Fatalf("source episode: %d %v", code, b)
	}
	ep, _ := b["episode"].(map[string]any)
	rec, _ := ep["recall"].(map[string]any)
	if rec == nil || rec["mode"] != "hybrid" {
		t.Fatalf("episode source must include recall: %v", ep)
	}
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// ---------- Today signal/nudges sections ----------

func TestTodayHasSignalAndNudges(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = srv
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/today", nil)
	if code != 200 {
		t.Fatalf("today: %d %v", code, b)
	}
	if _, ok := b["signal"]; !ok {
		t.Fatalf("today must include signal section: %v", mapKeys37(b))
	}
	if _, ok := b["nudges"]; !ok {
		t.Fatalf("today must include nudges section: %v", mapKeys37(b))
	}
}

func mapKeys37(m map[string]any) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}
