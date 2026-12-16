package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/store"
)

// councilTestEngine builds an engine whose Complete plays a script:
// first reply = delegate_task verifier, then __done__. CouncilAutoFn is
// replaced per-test.
func councilTestEngine(t *testing.T, mode string) (*Engine, *Tools) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SetCouncilAutoSettings(store.CouncilAutoSettings{Mode: mode}); err != nil {
		t.Fatal(err)
	}
	tools := &Tools{DB: db, DataDir: t.TempDir()}
	eng := &Engine{DB: db, Tools: tools, MaxSteps: 8, RunTimeout: 60 * time.Second}
	script := []string{
		`{"name":"delegate_task","args":{"goal":"check claim","role":"verifier"}}`,
		`{"name":"__done__","args":{"summary":"done after checks","evidence":[]}}`,
	}
	var mu = &struct{ i int }{}
	eng.Complete = func(ctx context.Context, prompt string) (string, error) {
		// The prompt contains GOAL at start; script by call order via a
		// simple counter encoded in the closure struct.
		idx := mu.i
		mu.i++
		if idx < len(script) {
			return script[idx], nil
		}
		return script[len(script)-1], nil
	}
	tools.DelegateFn = func(ctx context.Context, goal, contextText, role, model string, timeoutS int, allowNested bool, budget int, allowTools []string) (string, error) {
		return `{"status":"done","summary":"I disagree: the claim contradicts the evidence — low confidence.","evidence":["e"],"child_run_id":"c1"}`, nil
	}
	return eng, tools
}

func runAndWait(t *testing.T, eng *Engine) *Run {
	t.Helper()
	r := eng.Start("verify the claim")
	select {
	case <-r.Done:
	case <-time.After(20 * time.Second):
		t.Fatal("run did not finish in 20s")
	}
	return r
}

func councilSteps(r *Run) []Step {
	var out []Step
	for _, s := range r.Steps {
		if s.Tool == "council_review" || s.Tool == "council_auto" {
			out = append(out, s)
		}
	}
	return out
}

func TestHasDissentMarkers(t *testing.T) {
	yes := []string{
		"I disagree with the conclusion.", "Evidence contradicts X", "The claim does not hold.",
		"Result: low confidence", "Verification failed", "facts refuted",
	}
	no := []string{"All checks pass.", "Confirmed: 42", "agreement reached", ""}
	for _, s := range yes {
		if !HasDissent(s) {
			t.Errorf("want dissent: %q", s)
		}
	}
	for _, s := range no {
		if HasDissent(s) {
			t.Errorf("want no dissent: %q", s)
		}
	}
}

func TestSelectCouncilMembersFamilies(t *testing.T) {
	provs := []store.Provider{
		{ID: 1, Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Models: []string{"gpt-4o-mini"}, Enabled: true},
		{ID: 2, Name: "OpenAI-2", BaseURL: "https://api.openai.com/v1", Models: []string{"gpt-4o"}, Enabled: true},
		{ID: 3, Name: "Ollama", BaseURL: "http://127.0.0.1:11434/v1", Models: []string{"llama3.2:3b"}, Enabled: true},
		{ID: 4, Name: "Disabled", BaseURL: "https://x.example/v1", Models: []string{"m"}, Enabled: false},
	}
	members, fams := SelectCouncilMembers(provs)
	if fams != 2 || len(members) != 2 {
		t.Fatalf("members=%v families=%d want 2/2", members, fams)
	}
	if members[0] != "OpenAI:gpt-4o-mini" || members[1] != "Ollama:llama3.2:3b" {
		t.Fatalf("members=%v", members)
	}
	// Single family ⇒ 1 member, auto must skip.
	m1, f1 := SelectCouncilMembers(provs[:2])
	if f1 != 1 || len(m1) != 1 {
		t.Fatalf("single-family: %v %d", m1, f1)
	}
}

func TestAutoCouncilOffNeverFires(t *testing.T) {
	eng, tools := councilTestEngine(t, "off")
	called := false
	tools.CouncilAutoFn = func(ctx context.Context, goal, disputed string) (string, []string, string, error) {
		called = true
		return "transcript", []string{"a:b"}, "", nil
	}
	r := runAndWait(t, eng)
	if called {
		t.Fatal("CouncilAutoFn called while mode=off")
	}
	if cs := councilSteps(r); len(cs) != 0 {
		t.Fatalf("council steps=%+v want none", cs)
	}
}

func TestAutoCouncilSkipsSingleFamily(t *testing.T) {
	eng, tools := councilTestEngine(t, "on_disagreement")
	tools.CouncilAutoFn = func(ctx context.Context, goal, disputed string) (string, []string, string, error) {
		return "", []string{"openai:gpt-4o-mini"}, "fewer than 2 distinct provider families configured (1)", nil
	}
	r := runAndWait(t, eng)
	cs := councilSteps(r)
	if len(cs) != 1 || cs[0].Tool != "council_auto" || !strings.Contains(cs[0].Output, "skipped") {
		t.Fatalf("steps=%+v want one council_auto skip", cs)
	}
}

func TestAutoCouncilFiresOnce(t *testing.T) {
	eng, tools := councilTestEngine(t, "on_disagreement")
	calls := 0
	tools.CouncilAutoFn = func(ctx context.Context, goal, disputed string) (string, []string, string, error) {
		calls++
		if !strings.Contains(disputed, "disagree") {
			t.Errorf("disputed excerpt missing dissent: %q", disputed)
		}
		return "Council on: x\n- [a] yes\n- [b] no\nVerifier: split.", []string{"a:m1", "b:m2"}, "", nil
	}
	r := runAndWait(t, eng)
	if calls != 1 {
		t.Fatalf("calls=%d want 1", calls)
	}
	cs := councilSteps(r)
	if len(cs) != 1 || cs[0].Tool != "council_review" || !cs[0].Success {
		t.Fatalf("steps=%+v want one successful council_review", cs)
	}
	if !strings.Contains(cs[0].Output, "Verifier") {
		t.Fatalf("output=%q", cs[0].Output)
	}
	// Audit journalled.
	entries, err := eng.DB.ListAudit(20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if e.Action == "council_auto_fired" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit missing council_auto_fired: %+v", entries)
	}
}
