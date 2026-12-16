package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cognos/internal/agent"
	"cognos/internal/automation"
	"cognos/internal/device"
	"cognos/internal/store"
)

// ---------- Stage 1: word-boundary matching + confidence ----------

func TestWordBoundaryMatching38(t *testing.T) {
	if k, _ := entityMention("Welcome to California", "Ali"); k != "" {
		t.Fatalf("Ali must not match inside California, got %q", k)
	}
	if k, c := entityMention("Ali sent the scan", "Ali"); k != "exact" || c != 1 {
		t.Fatalf("exact mention expected, got %q/%d", k, c)
	}
	if k, _ := entityMention("new york office", "New York"); k != "exact" {
		t.Fatalf("phrase entity must match, got %q", k)
	}
	if k, _ := entityMention("newyork office", "New York"); k != "" {
		t.Fatalf("phrase must not match joined token, got %q", k)
	}
}

func TestGenericEntityWeak38(t *testing.T) {
	if !isGenericEntity("today") || !isGenericEntity("Work") {
		t.Fatal("today/work must be generic")
	}
	if isGenericEntity("Ali") || isGenericEntity("Zainab") {
		t.Fatal("person names must not be generic")
	}
	c := nudgeConfidence(nudgeMatchInput{MatchKind: "task_title", Mentions: 3, HasTask: true, Generic: true})
	if c >= 40 {
		t.Fatalf("generic entity must score weak, got %d", c)
	}
}

func TestConfidenceOrdering38(t *testing.T) {
	task := nudgeConfidence(nudgeMatchInput{MatchKind: "task_title", Mentions: 2, HasTask: true, EntityIsPerson: true})
	subj := nudgeConfidence(nudgeMatchInput{MatchKind: "relation_subject", RelationConf: 0.9})
	obj := nudgeConfidence(nudgeMatchInput{MatchKind: "relation_object", RelationConf: 0.9})
	body := nudgeConfidence(nudgeMatchInput{MatchKind: "body"})
	fts := nudgeConfidence(nudgeMatchInput{MatchKind: "fts"})
	if !(task > subj && subj > obj && obj > body && body > fts) {
		t.Fatalf("ordering task>subj>obj>body>fts expected, got %d %d %d %d %d", task, subj, obj, body, fts)
	}
	// Determinism.
	a := nudgeConfidence(nudgeMatchInput{MatchKind: "title", Mentions: 2})
	b := nudgeConfidence(nudgeMatchInput{MatchKind: "title", Mentions: 2})
	if a != b {
		t.Fatalf("confidence must be deterministic")
	}
}

func seedAli38(t *testing.T, db *store.DB) {
	t.Helper()
	if _, err := db.EnsureEntity("person", "Ali"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.UpsertRelation("Ali", "open_task", "send visa scan", "person", 0.9, 0, "test38"); err != nil {
		t.Fatal(err)
	}
}

func TestWeakSubstringCreatesNoNudge38(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	seedAli38(t, db)
	// "California" contains "ali" as substring only — no word-boundary hit.
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "California trip", Text: "flights booked"})
	rows, _ := db.ListMemoryNudges(10, true)
	if len(rows) != 0 {
		t.Fatalf("substring-only mention must create no nudge, got %d", len(rows))
	}
	// Exact title mention creates one with evidence + confidence.
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "scan please"})
	rows, _ = db.ListMemoryNudges(10, true)
	if len(rows) != 1 {
		t.Fatalf("expected 1 nudge, got %d", len(rows))
	}
	n := rows[0]
	if n.MatchKind == "" || n.Confidence <= 0 {
		t.Fatalf("nudge must carry match_kind+confidence: %+v", n)
	}
	if !strings.Contains(n.Reason, "mentioned in title") {
		t.Fatalf("reason must carry evidence: %q", n.Reason)
	}
}

// ---------- Stage 2: budget + quiet holding ----------

func TestBudgetDailyCap38(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	// Strict-ish: daily cap 1 via setting.
	_ = db.SetSetting(nudgeBudgetSetting, `{"daily_cap":1,"window_cap":10,"window_hours":6}`)
	for _, name := range []string{"Ali", "Zainab", "Maya"} {
		_, _ = db.EnsureEntity("person", name)
		_, _, _ = db.UpsertRelation(name, "prefers", "morning briefs", "person", 0.9, 0, "test38")
	}
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "hi"})
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Zainab", Text: "hi"})
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Maya", Text: "hi"})
	rows, _ := db.ListMemoryNudges(10, true)
	if len(rows) != 1 {
		t.Fatalf("daily cap 1 must store exactly 1, got %d", len(rows))
	}
	counts, _ := db.SuppressionCounts()
	if counts["budget_daily"] < 2 {
		t.Fatalf("budget_daily suppressions must be counted, got %v", counts)
	}
}

func TestQuietHolding38(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	seedAli38(t, db)
	// Always-on quiet window covering now (start/end around current time).
	now := time.Now()
	start := now.Add(-time.Hour).Format("15:04")
	end := now.Add(time.Hour).Format("15:04")
	qh := QuietHours{Enabled: true, Start: start, End: end}
	b, _ := json.Marshal(qh)
	_ = db.SetSetting(quietHoursSetting, string(b))
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "scan please"})
	rows, _ := db.ListMemoryNudges(10, true)
	if len(rows) != 1 {
		t.Fatalf("quiet-held nudge must be stored, got %d", len(rows))
	}
	n := rows[0]
	if n.Band != "quiet" {
		t.Fatalf("band must be quiet during quiet hours, got %q", n.Band)
	}
	if n.DeliverAfter.IsZero() {
		t.Fatal("quiet nudge must carry deliver_after")
	}
	if eff := effectiveNudgeBand(n, now); eff != "quiet" {
		t.Fatalf("during window effective band must stay quiet, got %q", eff)
	}
	if eff := effectiveNudgeBand(n, n.DeliverAfter.Add(time.Minute)); eff != "digest" {
		t.Fatalf("after deliver_after effective band must be digest, got %q", eff)
	}
	// Legacy soon rows surface as digest.
	legacy := store.MemoryNudge{Band: "soon"}
	if eff := effectiveNudgeBand(legacy, now); eff != "digest" {
		t.Fatalf("legacy soon must surface as digest, got %q", eff)
	}
}

func TestSensitivityBands38(t *testing.T) {
	strict, _ := parseSensitivity("strict")
	bal, _ := parseSensitivity("balanced")
	pro, _ := parseSensitivity("proactive")
	conf := 58 // between proactive strong (50) and balanced medium (40)/strong (65)
	if bandForConfidence(conf, pro) != "break" || bandForConfidence(conf, strict) != "weak" {
		t.Fatalf("sensitivity must move bands: pro=%s strict=%s",
			bandForConfidence(conf, pro), bandForConfidence(conf, strict))
	}
	if bandForConfidence(conf, bal) != "digest" {
		t.Fatalf("balanced conf 58 must be digest, got %s", bandForConfidence(conf, bal))
	}
}

// ---------- Stage 3: feedback loop + stats ----------

func TestFeedbackDemoteAndSnooze38(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	seedAli38(t, db)
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "scan please"})
	rows, _ := db.ListMemoryNudges(10, true)
	if len(rows) != 1 {
		t.Fatalf("seed nudge expected, got %d", len(rows))
	}
	id := rows[0].ID
	// not_relevant twice on the pair (two nudges, separate days via dedupe keys differ by topic? use same row actions + manual inserts)
	for i := 0; i < 2; i++ {
		code, b := doJSON(t, ts, tok, "POST", "/api/v1/memory/nudges/dismiss", map[string]any{"id": id, "verdict": "not_relevant"})
		if code != 200 {
			t.Fatalf("not_relevant %d: %d %v", i, code, b)
		}
	}
	// Pair with 2 not_relevant must suppress future (digest→suppressed).
	m, _ := db.NudgeFeedbackMap()
	fb := m["ali|open_task"]
	if fb.NotRelevant != 2 {
		t.Fatalf("expected 2 not_relevant in learning map, got %+v (%v)", fb, m)
	}
	// Snooze entity 7d via dismiss payload, then trigger must not create.
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/memory/nudges/dismiss", map[string]any{"id": id, "snooze_days": 7})
	if code != 200 {
		t.Fatalf("snooze: %d %v", code, b)
	}
	_, _ = db.EnsureEntity("person", "Zainab")
	_, _, _ = db.UpsertRelation("Zainab", "prefers", "morning briefs", "person", 0.9, 0, "test38")
	before, _ := db.ListMemoryNudges(50, true)
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "scan again"})
	after, _ := db.ListMemoryNudges(50, true)
	if len(after) != len(before) {
		t.Fatalf("snoozed/demoted entity must not create nudges (%d -> %d)", len(before), len(after))
	}
	// Stats endpoint shape + auth.
	code, b = doJSON(t, ts, tok, "GET", "/api/v1/memory/nudges/stats?days=28", nil)
	if code != 200 || b["created"] == nil || b["acceptance_rate"] == nil {
		t.Fatalf("stats shape: %d %v", code, b)
	}
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/memory/nudges/stats", "", nil)
	if code != 401 {
		t.Fatalf("stats without token = %d, want 401", code)
	}
	// Reset clears learning.
	code, _ = doJSON(t, ts, tok, "POST", "/api/v1/memory/nudges/reset", map[string]any{})
	if code != 200 {
		t.Fatalf("reset: %d", code)
	}
	m2, _ := db.NudgeFeedbackMap()
	if len(m2) != 0 {
		t.Fatalf("reset must clear learning map, got %v", m2)
	}
}

func TestStatsMath38(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	now := time.Now()
	mk := func(entity string, opened, dismissed bool, verdict string, expired bool) {
		exp := now.Add(48 * time.Hour)
		if expired {
			exp = now.Add(-time.Hour)
		}
		_, _, _ = db.AddMemoryNudge(store.MemoryNudge{
			EntityKey: entity, TopicKey: "fact", DedupeKey: entity + "|fact|" + now.Format("2006-01-02") + verdict + itoaMin3(len(entity)+openedCount(opened)),
			Title: "t", Body: "b", Reason: "r", Band: "digest", MatchKind: "title", Confidence: 60,
			Opened: opened, Dismissed: dismissed, Verdict: verdict,
			CreatedAt: now.Add(-time.Hour), ExpiresAt: exp,
		})
	}
	_ = mk
	// Direct inserts with unique dedupe keys.
	for i, spec := range []struct {
		opened, dismissed, verdict string
		expired                    bool
	}{
		{"1", "", "opened", false},
		{"", "1", "dismissed", false},
		{"1", "", "opened", false},
		{"", "", "", true},
	} {
		exp := now.Add(48 * time.Hour)
		if spec.expired {
			exp = now.Add(-time.Hour)
		}
		_, created, err := db.AddMemoryNudge(store.MemoryNudge{
			EntityKey: "e" + itoaMin3(i), TopicKey: "fact",
			DedupeKey: "e" + itoaMin3(i) + "|f|x",
			Title:     "t", Body: "b", Reason: "r", Band: "digest", MatchKind: "title", Confidence: 60,
			Opened: spec.opened == "1", Dismissed: spec.dismissed == "1", Verdict: spec.verdict,
			CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: exp,
		})
		if err != nil || !created {
			t.Fatalf("seed %d: created=%v err=%v", i, created, err)
		}
	}
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/nudges/stats?days=28", nil)
	if code != 200 {
		t.Fatalf("stats: %d %v", code, b)
	}
	if b["created"].(float64) != 4 || b["opened"].(float64) != 2 || b["dismissed"].(float64) != 1 || b["expired_unseen"].(float64) != 1 {
		t.Fatalf("stats counts wrong: %+v", b)
	}
	// acceptance = opened/(opened+dismissed+not_relevant) = 2/3 ≈ 66.7
	if acc := b["acceptance_rate"].(float64); acc < 66 || acc > 67 {
		t.Fatalf("acceptance ~66.7 expected, got %v", acc)
	}
}

func openedCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------- Stage 4: digest completion ----------

func TestMorningBriefingReceipts38(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	seedAli38(t, db)
	srv.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: "Ali", Text: "scan please"})
	// Failing + due jobs.
	_, _ = db.CreateJob(store.Job{Name: "failjob38", ScheduleKind: "daily", ScheduleExpr: "07:30", Action: "notify", Enabled: true, LastStatus: "error", LastError: "boom"})
	_, _ = db.CreateJob(store.Job{Name: "duejob38", ScheduleKind: "daily", ScheduleExpr: "09:00", Action: "notify", Enabled: true, NextRunAt: time.Now().Add(2 * time.Hour)})
	_, _ = db.CreateJob(store.Job{Name: "farjob38", ScheduleKind: "daily", ScheduleExpr: "07:30", Action: "notify", Enabled: true, NextRunAt: time.Now().Add(72 * time.Hour)})

	text := briefingText38(t, srv)
	if !strings.Contains(text, "Related nudges:") {
		t.Fatalf("briefing must include nudges:\n%s", text)
	}
	if !strings.Contains(text, "Failing jobs:") || !strings.Contains(text, "failjob38") {
		t.Fatalf("briefing must name failing jobs:\n%s", text)
	}
	if !strings.Contains(text, "Due in next 24h:") || !strings.Contains(text, "duejob38") {
		t.Fatalf("briefing must list jobs due soon:\n%s", text)
	}
	if strings.Contains(text, "farjob38") {
		t.Fatalf("briefing must NOT dump far-future jobs:\n%s", text)
	}
	if strings.Contains(text, "Scheduled jobs active:") {
		t.Fatalf("old all-jobs dump must be gone:\n%s", text)
	}
}

func briefingText38(t *testing.T, srv *Server) string {
	t.Helper()
	return morningBriefingText38(t, srv)
}

func morningBriefingText38(t *testing.T, srv *Server) string {
	t.Helper()
	return automation.MorningBriefing(context.Background(), srv.DB, device.TelemetrySnapshot{})
}

func nextDailyAfter38(from time.Time, hhmm string) time.Time {
	// Daily templates store ScheduleKind "daily" + expr "HH:MM"; the
	// scheduler's NextRun handles cron/interval. Express daily as
	// cron "M H * * *" and verify tomorrow's fire time.
	parts := strings.Split(hhmm, ":")
	if len(parts) != 2 {
		return from.Add(24 * time.Hour)
	}
	return agent.NextCron(parts[1]+" "+parts[0]+" * * *", from)
}

func TestDailyRecurrence38(t *testing.T) {
	// After a daily 07:30 run at 07:30, next fire must be tomorrow 07:30.
	runAt := time.Date(2026, 1, 5, 7, 30, 0, 0, time.Local)
	next := nextDailyAfter38(runAt, "07:30")
	want := time.Date(2026, 1, 6, 7, 30, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Fatalf("daily recurrence: got %v want %v", next, want)
	}
	// Evening 19:00 same rule.
	runAtE := time.Date(2026, 1, 5, 19, 0, 0, 0, time.Local)
	nextE := nextDailyAfter38(runAtE, "19:00")
	wantE := time.Date(2026, 1, 6, 19, 0, 0, 0, time.Local)
	if !nextE.Equal(wantE) {
		t.Fatalf("evening recurrence: got %v want %v", nextE, wantE)
	}
}

func TestEveningTemplateIdempotent38(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/templates", map[string]any{"id": "evening_wrap"})
	if code != 200 {
		t.Fatalf("evening create: %d %v", code, b)
	}
	jobs1, _ := db.ListJobs()
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/templates", map[string]any{"id": "evening_wrap"})
	if code != 200 || b["already"] != true {
		t.Fatalf("second evening create must be already: %d %v", code, b)
	}
	jobs2, _ := db.ListJobs()
	if len(jobs2) != len(jobs1) {
		t.Fatalf("idempotent create must not duplicate jobs (%d -> %d)", len(jobs1), len(jobs2))
	}
	found := false
	for _, j := range jobs2 {
		if j.Name == "🌇 Evening wrap" && j.Action == "evening_briefing" {
			found = true
		}
	}
	if !found {
		t.Fatal("evening wrap job missing")
	}
}

// ---------- Stage 5: LLM summary gating ----------

func TestDigestLLMGating38(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	ctx := context.Background()
	// Default off: hook nil + setting unset ⇒ empty.
	if out := srv.maybeDigestSummary(ctx, "receipts"); out != "" {
		t.Fatalf("default must be receipts-only, got %q", out)
	}
	// Stub hook present ⇒ labelled output.
	old := digestLLMSummaryHook
	digestLLMSummaryHook = func(ctx context.Context, s *Server, receipts string) string {
		return "short summary"
	}
	defer func() { digestLLMSummaryHook = old }()
	out := srv.maybeDigestSummary(ctx, "receipts")
	if !strings.Contains(out, "Model summary (may err") || !strings.Contains(out, "short summary") {
		t.Fatalf("hook output must be labelled, got %q", out)
	}
	// Stub hook empty ⇒ empty (never faked).
	digestLLMSummaryHook = func(ctx context.Context, s *Server, receipts string) string { return "" }
	if out := srv.maybeDigestSummary(ctx, "receipts"); out != "" {
		t.Fatalf("empty hook must stay absent, got %q", out)
	}
	digestLLMSummaryHook = old
}

func TestNudgeControlsAuth38(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = srv
	for _, p := range []string{"/api/v1/memory/nudges/stats", "/api/v1/memory/nudges/controls"} {
		code, _ := doReq(t, "GET", ts.URL+p, "", nil)
		if code != 401 {
			t.Fatalf("%s without token = %d, want 401", p, code)
		}
	}
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/memory/nudges/controls", map[string]any{"sensitivity": "strict"})
	if code != 200 || b["sensitivity"] != "strict" {
		t.Fatalf("controls set: %d %v", code, b)
	}
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/memory/nudges/controls", map[string]any{"sensitivity": "bogus"})
	if code != 400 {
		t.Fatalf("bogus sensitivity must 400, got %d %v", code, b)
	}
}
