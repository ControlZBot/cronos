package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/store"
)

func TestCheckTrustExternalNeedsInstructionOrGrant(t *testing.T) {
	c := ToolContract{Name: "github_issue_create", Risk: RiskExternal, Scope: "github:write", Source: "builtin"}
	// Bare agent goal must never authorize an external write.
	if err := CheckTrust(context.Background(), c, map[string]any{}); err == nil {
		t.Fatal("external write without instruction/grant must be denied")
	}
	// Exact instruction (live user ask) allows.
	ctx := WithTrustContext(context.Background(), TrustContext{Surface: "chat", ExactInstruction: true})
	if err := CheckTrust(ctx, c, map[string]any{}); err != nil {
		t.Fatalf("exact instruction should allow: %v", err)
	}
	// Remembered grant allows.
	ctx = WithTrustContext(context.Background(), TrustContext{Surface: "agent", GrantedScopes: map[string]bool{"github:write": true}})
	if err := CheckTrust(ctx, c, map[string]any{}); err != nil {
		t.Fatalf("grant should allow: %v", err)
	}
	// High-access allows routine external work.
	ctx = WithTrustContext(context.Background(), TrustContext{Surface: "agent", HighAccess: true})
	if err := CheckTrust(ctx, c, map[string]any{}); err != nil {
		t.Fatalf("high-access should allow: %v", err)
	}
}

func TestCheckTrustReadsPassFreely(t *testing.T) {
	c := ToolContract{Name: "github_me", Risk: RiskRead, Source: "builtin"}
	if err := CheckTrust(context.Background(), c, map[string]any{}); err != nil {
		t.Fatalf("reads must pass without any instruction: %v", err)
	}
}

func TestCheckTrustDestructiveWithoutSnapshotHookFailsClosed(t *testing.T) {
	c := ToolContract{Name: "workspace_delete", Risk: RiskDestructive, Scope: "tool:workspace_delete", Source: "builtin"}
	ctx := WithTrustContext(context.Background(), TrustContext{Surface: "agent", RequireSnapshot: true})
	err := CheckTrust(ctx, c, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Fatalf("destructive work without snapshot manager must fail closed, got %v", err)
	}
}

func TestSkillHashChangesOnContentChange(t *testing.T) {
	steps := []SkillStep{{Tool: "memory_search", Args: map[string]any{"q": "x"}}}
	h1 := SkillContentHash("goal", steps, []string{"memory_search"})
	steps2 := []SkillStep{{Tool: "memory_search", Args: map[string]any{"q": "y"}}}
	h2 := SkillContentHash("goal", steps2, []string{"memory_search"})
	if h1 == h2 {
		t.Fatal("skill approval hash must change when steps change")
	}
}

func TestDistillRunOnlySuccessfulRuns(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateAgentRun("run-ok", "summarize the inbox", "user"); err != nil {
		t.Fatal(err)
	}
	_ = db.AddAgentStep("run-ok", 0, "gmail_list", map[string]any{"q": "inbox"}, "2 messages", "", true, time.Now())
	_ = db.AddAgentStep("run-ok", 1, "memory_search", map[string]any{"q": "inbox"}, "", "boom", false, time.Now())
	_ = db.UpdateAgentRunStatus("run-ok", "done", "")

	sk, note, err := DistillRun(db, "run-ok", "inbox-triage")
	if err != nil {
		t.Fatal(err)
	}
	if sk.State != SkillStateSandbox {
		t.Fatalf("distilled skill must start sandboxed, got %q", sk.State)
	}
	if sk.SourceRunID != "run-ok" {
		t.Fatalf("provenance missing: %+v", sk)
	}
	if !strings.Contains(note, "dropped") {
		t.Fatalf("note must report dropped steps honestly: %q", note)
	}
	steps := ParseSkillSteps(sk.StepsJSON)
	if len(steps) != 1 || steps[0].Tool != "gmail_list" {
		t.Fatalf("only successful steps distill, got %+v", steps)
	}

	// Failed runs never distill.
	if err := db.CreateAgentRun("run-bad", "break things", "user"); err != nil {
		t.Fatal(err)
	}
	_ = db.AddAgentStep("run-bad", 0, "memory_search", map[string]any{}, "x", "", true, time.Now())
	_ = db.UpdateAgentRunStatus("run-bad", "failed", "nope")
	if _, _, err := DistillRun(db, "run-bad", "nope"); err == nil {
		t.Fatal("failed run must not distill into a skill")
	}
}

func TestEcoDeepSleepAfterTenIdleMinutes(t *testing.T) {
	now := time.Now()
	eco := NewEcoController()
	eco.SetMode(EcoAuto)
	eco.Sample = func() EcoInputs {
		return EcoInputs{
			BatteryPct: 50, BatteryKnown: true, Charging: false,
			// Sentinel engages at 15m idle (ecoIdleSentinelAfter); deep
			// sleep additionally requires >=10m with no AI work — so at
			// 16m idle + no AI work, Cronos is asleep well past the
			// approved 10-minute no-work window.
			LastActivity: now.Add(-16 * time.Minute), Now: now,
		}
	}
	sleeps := 0
	eco.OnDeepSleep = func(ctx context.Context) { sleeps++ }
	eco.AIActiveFn = func() bool { return false }
	st := eco.Tick(context.Background())
	if st.State != EcoDeepSleep || st.Power != EcoDeepSleep {
		t.Fatalf("expected deep_sleep after 16m idle with no AI work, got state=%q power=%q", st.State, st.Power)
	}
	if sleeps != 1 {
		t.Fatalf("OnDeepSleep must fire exactly once per sleep entry, got %d", sleeps)
	}
	// Second tick stays asleep without re-firing.
	_ = eco.Tick(context.Background())
	if sleeps != 1 {
		t.Fatalf("OnDeepSleep re-fired while already asleep: %d", sleeps)
	}
	// Active AI work blocks sleep entirely.
	eco.AIActiveFn = func() bool { return true }
	st = eco.Tick(context.Background())
	if st.State == EcoDeepSleep {
		t.Fatal("deep sleep must never engage while AI work is active")
	}
}
