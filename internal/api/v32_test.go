package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cognos/internal/agent"
	"cognos/internal/memory"
	"cognos/internal/store"
)

// ---------- eco state machine ----------

func ecoWith(sample agent.EcoInputs) *agent.EcoController {
	e := agent.NewEcoController()
	e.Sample = func() agent.EcoInputs { return sample }
	return e
}

func TestEcoStateMachine(t *testing.T) {
	now := time.Date(2026, 12, 16, 1, 7, 0, 0, time.UTC)
	base := agent.EcoInputs{Now: now, BatteryPct: 80, BatteryKnown: true, LastActivity: now.Add(-2 * time.Minute)}

	// idle 2m, discharging, battery fine ⇒ active
	e := ecoWith(base)
	if e.IsSentinel() {
		t.Fatal("recent activity should be active")
	}
	// idle 20m discharging ⇒ sentinel
	e2 := ecoWith(agent.EcoInputs{Now: now, BatteryPct: 80, BatteryKnown: true, LastActivity: now.Add(-20 * time.Minute)})
	if !e2.IsSentinel() {
		t.Fatal("idle 20m discharging should be sentinel")
	}
	// charging wins over idle
	e3 := ecoWith(agent.EcoInputs{Now: now, BatteryPct: 80, BatteryKnown: true, Charging: true, LastActivity: now.Add(-3 * time.Hour)})
	if e3.IsSentinel() {
		t.Fatal("charging should be active even when idle")
	}
	// battery floor immediate sentinel
	e4 := ecoWith(agent.EcoInputs{Now: now, BatteryPct: 12, BatteryKnown: true, LastActivity: now})
	if !e4.IsSentinel() {
		t.Fatal("battery <20% should be sentinel immediately")
	}
	// low battery but charging ⇒ active (charging wins)
	e5 := ecoWith(agent.EcoInputs{Now: now, BatteryPct: 12, BatteryKnown: true, Charging: true, LastActivity: now})
	if e5.IsSentinel() {
		t.Fatal("charging should beat battery floor")
	}
	// manual quiet wins over everything (even charging)
	e6 := ecoWith(base)
	e6.SetMode(agent.EcoQuiet)
	if !e6.IsSentinel() {
		t.Fatal("mode=quiet should force sentinel")
	}
	// manual always_on wins over idle/battery
	e7 := ecoWith(agent.EcoInputs{Now: now, BatteryPct: 10, BatteryKnown: true, LastActivity: now.Add(-5 * time.Hour)})
	e7.SetMode(agent.EcoAlwaysOn)
	if e7.IsSentinel() {
		t.Fatal("mode=always_on should force active")
	}
	// Tick fires catch-up on sentinel→active transition
	e8 := agent.NewEcoController()
	cur := agent.EcoInputs{Now: now, BatteryPct: 80, BatteryKnown: true, LastActivity: now.Add(-time.Hour)}
	e8.Sample = func() agent.EcoInputs { return cur }
	e8.Tick(context.Background())
	caught := false
	e8.OnCatchUp = func(ctx context.Context) { caught = true }
	cur.Charging = true
	e8.Tick(context.Background())
	if !caught {
		t.Fatal("catch-up hook should fire on sentinel→active")
	}
	if st := e8.Status(cur); st.State != agent.EcoActive {
		t.Fatalf("state after catch-up = %q, want active", st.State)
	}
}

// ---------- tool tiers + sentinel wall ----------

func TestSentinelToolGate(t *testing.T) {
	now := time.Now()
	e := agent.NewEcoController()
	e.SetMode(agent.EcoQuiet)
	e.Sample = func() agent.EcoInputs { return agent.EcoInputs{Now: now} }
	tools := &agent.Tools{Eco: e}

	if got := agent.CostTierFor("memory_search"); got != "hot" {
		t.Fatalf("memory_search tier = %q, want hot", got)
	}
	if got := agent.CostTierFor("shell_exec"); got != "cold" {
		t.Fatalf("shell_exec tier = %q, want cold", got)
	}
	if got := agent.CostTierFor("some_custom_tool"); got != "cold" {
		t.Fatalf("unknown tool tier = %q, want cold (default)", got)
	}
	// Tier hints appear in the catalog
	foundHot := false
	for _, ti := range tools.ListTools() {
		if ti.Name == "memory_search" && strings.Contains(ti.Description, "[hot]") {
			foundHot = true
		}
		if ti.Name == "shell_exec" && !strings.Contains(ti.Description, "[cold]") {
			t.Fatalf("shell_exec missing [cold] hint: %q", ti.Description)
		}
	}
	if !foundHot {
		t.Fatal("memory_search missing [hot] hint in ListTools")
	}
	// Cold denied in sentinel (honest error, no execution)
	_, err := tools.Run(context.Background(), "shell_exec", map[string]any{"cmd": "echo hi"})
	if err == nil || !strings.Contains(err.Error(), "eco sentinel") {
		t.Fatalf("cold tool in sentinel err = %v, want eco sentinel denial", err)
	}
	// Hot allowed in sentinel (device_info needs DB? TelemetryFn nil ⇒ honest error path, not denial)
	_, err = tools.Run(context.Background(), "device_info", map[string]any{})
	if err != nil && strings.Contains(err.Error(), "eco sentinel") {
		t.Fatalf("hot tool wrongly denied in sentinel: %v", err)
	}
	// Always-on ⇒ cold allowed again
	e.SetMode(agent.EcoAlwaysOn)
	_, err = tools.Run(context.Background(), "shell_exec", map[string]any{"cmd": "echo ok", "timeout_s": 5})
	if err != nil && strings.Contains(err.Error(), "eco sentinel") {
		t.Fatalf("cold tool denied in always_on: %v", err)
	}
}

// ---------- task parser ----------

func TestParseTaskText(t *testing.T) {
	now := time.Date(2026, 12, 16, 1, 7, 0, 0, time.UTC) // Tuesday 01:07

	pt, err := ParseTaskText("remind me tomorrow at 9 to call Ali", now)
	if err != nil || pt.Kind != "reminder" {
		t.Fatalf("tomorrow-9 parse: %+v err=%v", pt, err)
	}
	if !strings.Contains(pt.Title, "call Ali") {
		t.Fatalf("reminder title = %q", pt.Title)
	}
	if at, _ := time.Parse(time.RFC3339, pt.FireAt); at.Hour() != 9 {
		t.Fatalf("reminder hour = %d, want 9 (%s)", at.Hour(), pt.FireAt)
	}

	pt, err = ParseTaskText("in 20 minutes ping me to stretch", now)
	if err != nil || pt.Kind != "reminder" {
		t.Fatalf("in-20m parse: %+v err=%v", pt, err)
	}
	if at, _ := time.Parse(time.RFC3339, pt.FireAt); !at.Equal(now.Add(20 * time.Minute)) {
		t.Fatalf("in-20m fire = %v, want +20m", at)
	}

	pt, err = ParseTaskText("when I plug in tonight, back up and re-embed", now)
	if err != nil || pt.Kind != "charging" {
		t.Fatalf("charging parse: %+v err=%v", pt, err)
	}
	if pt.Action != "backup" {
		t.Fatalf("charging action = %q, want backup", pt.Action)
	}

	pt, err = ParseTaskText("ping me if the visa thing changes", now)
	if err != nil || pt.Kind != "watcher" {
		t.Fatalf("watcher parse: %+v err=%v", pt, err)
	}
	if pt.Event != "ingest_done" {
		t.Fatalf("watcher event = %q", pt.Event)
	}

	if _, err := ParseTaskText("do a thing", now); err == nil {
		t.Fatal("unparseable should error honestly")
	}
	if _, err := ParseTaskText("", now); err == nil {
		t.Fatal("empty should error")
	}
}

// ---------- task persistence round-trip (HTTP) ----------

func TestTaskEndpoints(t *testing.T) {
	ts, tok := newTestServer(t)

	code, b := doReq(t, "POST", ts.URL+"/api/v1/tasks", tok, strings.NewReader(`{"text":"in 30 minutes ping me to drink water"}`))
	if code != 200 {
		t.Fatalf("create reminder: %d %s", code, b)
	}
	var resp struct {
		OK   bool       `json:"ok"`
		ID   int64      `json:"id"`
		Task ParsedTask `json:"task"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Task.Kind != "reminder" {
		t.Fatalf("resp = %+v", resp)
	}
	// persisted as a job? (visible via tasks/list)
	code, b = doReq(t, "GET", ts.URL+"/api/v1/tasks/list", tok, nil)
	if code != 200 {
		t.Fatalf("tasks/list: %d %s", code, b)
	}
	if !strings.Contains(string(b), resp.Task.Name) {
		t.Fatalf("reminder %q not in tasks/list: %s", resp.Task.Name, b)
	}

	// charging task persists
	code, b = doReq(t, "POST", ts.URL+"/api/v1/tasks", tok, strings.NewReader(`{"text":"when I plug in tonight, re-embed everything"}`))
	if code != 200 {
		t.Fatalf("create charging: %d %s", code, b)
	}
	code, b = doReq(t, "GET", ts.URL+"/api/v1/eco", tok, nil)
	if code != 200 || !strings.Contains(string(b), `"pending_charging_tasks":1`) {
		t.Fatalf("eco pending_charging = %d %s", code, b)
	}
	// parse-only does not persist
	code, b = doReq(t, "POST", ts.URL+"/api/v1/tasks/parse", tok, strings.NewReader(`{"text":"when I plug in, consolidate memory"}`))
	if code != 200 {
		t.Fatalf("parse: %d %s", code, b)
	}
	code, b = doReq(t, "GET", ts.URL+"/api/v1/eco", tok, nil)
	if !strings.Contains(string(b), `"pending_charging_tasks":1`) {
		t.Fatalf("parse persisted unexpectedly: %s", b)
	}
	// unparseable ⇒ honest 400
	code, _ = doReq(t, "POST", ts.URL+"/api/v1/tasks", tok, strings.NewReader(`{"text":"do a thing"}`))
	if code != 400 {
		t.Fatalf("unparseable code = %d, want 400", code)
	}
}

// ---------- clock packing ----------

func TestClockPacking(t *testing.T) {
	db, err := store.Open(storeTestPath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sess, err := db.CreateSession("clock-test", "auto_hybrid")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 1, 7, 0, 0, time.UTC) // Tuesday 01:07
	mk := func(role, content string, at time.Time) store.Episode {
		return store.Episode{SessionID: sess.ID, Role: role, Content: content,
			CreatedAt: at.UTC().Format("2006-01-02T15:04:05Z")}
	}
	turns := []store.Episode{
		mk("user", "hello, still up?", now.Add(-2*24*time.Hour)),                       // 2 days ago
		mk("assistant", "hey! yes, still here.", now.Add(-2*24*time.Hour+time.Minute)), // tight
		mk("user", "quick question about the visa", now.Add(-47*time.Minute)),          // 47m gap → [Mon 00:20]-ish prefix next
		mk("assistant", "sure, ask away.", now.Add(-46*time.Minute)),                   // tight
		mk("user", "what are you doing at 1 am", now.Add(-3*time.Minute)),              // >30m gap → prefix
	}
	_, userText, trace, err := memory.Pack(db, memory.PackInput{
		BudgetTokens: 4096, SessionID: sess.ID, Query: "1 am",
		RecentTurns: turns, Now: now,
		SessionStartedAt: now.Add(-2 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(userText, "[Clock]") {
		t.Fatalf("missing [Clock] block:\n%s", userText)
	}
	if !strings.Contains(userText, "Wednesday 16 Dec 2026, 01:07") {
		t.Fatalf("clock line wrong:\n%s", userText)
	}
	if trace.Clock == "" || !strings.Contains(trace.Clock, "Now:") {
		t.Fatalf("trace.clock missing: %+v", trace)
	}
	// ≥24h gap divider between turn 2 and 3? (turn2→turn3 gap is ~47h) → divider before turn3
	if !strings.Contains(userText, "day later") && !strings.Contains(userText, "days later") {
		t.Fatalf("missing ≥24h gap divider:\n%s", userText)
	}
	// >30m gap (turn4→turn5) gets a [Wed 01:04] style prefix
	if !strings.Contains(userText, "[Wed 01:04]") {
		t.Fatalf("missing >30m gap prefix:\n%s", userText)
	}
	// tight turns get NO prefix (hello/still here lines are bare)
	if strings.Contains(userText, "[Mon 01:07] user: hello") || strings.Contains(userText, "[Wed 01:07] user: hello") {
		t.Fatalf("tight turn wrongly prefixed:\n%s", userText)
	}
	// relative age in clock ("2 days ago" for session start)
	if !strings.Contains(userText, "2 days ago") {
		t.Fatalf("clock missing relative session age:\n%s", userText)
	}
}

// ---------- eco HTTP round-trip ----------

func TestEcoEndpoint(t *testing.T) {
	ts, tok := newTestServer(t)
	code, b := doReq(t, "GET", ts.URL+"/api/v1/eco", tok, nil)
	if code != 200 {
		t.Fatalf("GET eco: %d %s", code, b)
	}
	var st agent.EcoStatus
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if st.Mode != agent.EcoAuto {
		t.Fatalf("default mode = %q", st.Mode)
	}
	if len(st.HotTools) == 0 {
		t.Fatal("hot_tools empty")
	}
	// set quiet → sentinel
	code, b = doReq(t, "POST", ts.URL+"/api/v1/eco", tok, strings.NewReader(`{"mode":"quiet"}`))
	if code != 200 {
		t.Fatalf("POST eco quiet: %d %s", code, b)
	}
	var st2 agent.EcoStatus
	_ = json.Unmarshal(b, &st2)
	if st2.State != agent.EcoSentinel {
		t.Fatalf("state after quiet = %q, want sentinel (%s)", st2.State, b)
	}
	// bad mode ⇒ 400
	code, _ = doReq(t, "POST", ts.URL+"/api/v1/eco", tok, strings.NewReader(`{"mode":"loud"}`))
	if code != 400 {
		t.Fatalf("bad mode code = %d, want 400", code)
	}
	// catch-up sweep runs (200, state active after)
	code, b = doReq(t, "POST", ts.URL+"/api/v1/eco", tok, strings.NewReader(`{"catch_up":true}`))
	if code != 200 {
		t.Fatalf("catch-up: %d %s", code, b)
	}
}
