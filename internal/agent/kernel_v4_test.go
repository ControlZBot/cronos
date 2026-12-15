package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/store"
)

// fakeEngineForKernel builds an engine whose Complete always finishes with
// a summary (children) — used to exercise delegate_task scoping.
func fakeEngineForKernel(t *testing.T) (*Engine, *Tools) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tools := &Tools{DB: db, DataDir: t.TempDir()}
	eng := &Engine{DB: db, Tools: tools, MaxSteps: 6, RunTimeout: 30 * time.Second}
	eng.Complete = func(ctx context.Context, prompt string) (string, error) {
		return `{"name":"__done__","args":{"summary":"child done","evidence":["e1"]}}`, nil
	}
	// Wire DelegateFn like the API layer does.
	tools.DelegateFn = func(ctx context.Context, goal, contextText, role, model string, timeoutS int, allowNested bool, budget int, allowTools []string) (string, error) {
		parentID, parentDepth := "", 0
		if sc, ok := ScopeOf(ctx); ok {
			parentID, parentDepth = sc.RunID, sc.Depth
		}
		allowed := map[string]bool{}
		for _, x := range allowTools {
			allowed[x] = true
		}
		child := eng.StartChild(parentID, goal, role, model, time.Duration(timeoutS)*time.Second, budget, allowed, parentDepth)
		select {
		case <-child.Done:
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(timeoutS)*time.Second + 5*time.Second):
			return "", errTimeoutStr()
		}
		sum, ev := child.ChildResult()
		st, _ := child.Snapshot()["status"].(string)
		out := map[string]any{"status": st, "summary": sum, "evidence": ev, "child_run_id": child.ID}
		b, _ := json.Marshal(out)
		return string(b), nil
	}
	return eng, tools
}

func errTimeoutStr() error { return &kernelErr{"delegate timeout"} }

type kernelErr struct{ s string }

func (e *kernelErr) Error() string { return e.s }

func TestDelegateTaskScopeAndContract(t *testing.T) {
	_, tools := fakeEngineForKernel(t)
	res, err := tools.Run(context.Background(), "delegate_task", map[string]any{
		"goal": "research X", "role": "researcher",
	})
	if err != nil {
		t.Fatalf("delegate failed: %v", err)
	}
	var contract map[string]any
	if err := json.Unmarshal([]byte(res.Output), &contract); err != nil {
		t.Fatalf("contract not JSON: %v (%s)", err, res.Output)
	}
	if contract["summary"] != "child done" {
		t.Fatalf("summary=%v full=%s", contract["summary"], res.Output)
	}
	if st, _ := contract["status"].(string); st != "done" {
		t.Fatalf("status=%v full=%s", st, res.Output)
	}
}

func TestDelegateDepthGate(t *testing.T) {
	_, tools := fakeEngineForKernel(t)
	// Simulate a depth-1 parent scope: nested delegate without allow_nested refused.
	ctx := context.WithValue(context.Background(), runScopeKey{}, runScope{runID: "run-x", depth: 1, allowed: map[string]bool{"delegate_task": true}})
	_, err := tools.Run(ctx, "delegate_task", map[string]any{"goal": "nested"})
	if err == nil || !strings.Contains(err.Error(), "flat by default") {
		t.Fatalf("expected flat-depth refusal, got err=%v", err)
	}
	// Depth 2 always refused.
	ctx2 := context.WithValue(context.Background(), runScopeKey{}, runScope{runID: "run-y", depth: 2, allowed: map[string]bool{"delegate_task": true}})
	_, err = tools.Run(ctx2, "delegate_task", map[string]any{"goal": "deeper", "allow_nested": true})
	if err == nil || !strings.Contains(err.Error(), "max depth 2") {
		t.Fatalf("expected max-depth refusal, got err=%v", err)
	}
}

func TestChildScopeEnforcedInRun(t *testing.T) {
	_, tools := fakeEngineForKernel(t)
	ctx := context.WithValue(context.Background(), runScopeKey{}, runScope{
		runID: "run-x", role: "researcher", depth: 1,
		allowed: map[string]bool{"memory_search": true},
	})
	_, err := tools.Run(ctx, "shell_exec", map[string]any{"cmd": "echo hi"})
	if err == nil || !strings.Contains(err.Error(), "not in this subagent") {
		t.Fatalf("expected scope denial, got err=%v", err)
	}
}

func TestForgeDenylistAndRepair(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tools := &Tools{DB: db, DataDir: t.TempDir()}

	// Denylist: destructive rm blocked before any exec.
	manifest := map[string]any{
		"name": "wr", "description": "wipes", "entry": "main.sh", "runtime": "shell",
		"permissions": []any{"exec"},
		"tests":       []any{map[string]any{"args": map[string]any{}, "expect_substr": "x"}},
	}
	_, err = tools.Run(context.Background(), "forge_tool", map[string]any{
		"manifest": manifest, "script": "#!/bin/sh\nrm -rf / --no-preserve-root\n",
	})
	if err == nil || !strings.Contains(err.Error(), "BLOCKED by denylist") {
		t.Fatalf("expected denylist block, got err=%v", err)
	}
	// Egress without net blocked.
	_, err = tools.Run(context.Background(), "forge_tool", map[string]any{
		"manifest": manifest, "script": "#!/bin/sh\ncurl -s https://example.com\n",
	})
	if err == nil || !strings.Contains(err.Error(), "network egress") {
		t.Fatalf("expected egress block, got err=%v", err)
	}
	// Repair feedback: failing test returns corrective guidance, nothing installs.
	_, err = tools.Run(context.Background(), "forge_tool", map[string]any{
		"manifest": manifest, "script": "#!/bin/sh\necho hello\n",
	})
	if err == nil || !strings.Contains(err.Error(), "resubmit") {
		t.Fatalf("expected repair feedback, got err=%v", err)
	}
	if _, err := tools.Run(context.Background(), "wr", map[string]any{}); err == nil {
		t.Fatal("rejected forge must not be callable")
	}
	// Good forge installs RESTRICTED (unapproved tier disclosed).
	good := map[string]any{
		"name": "oktool", "description": "echoes hi", "entry": "main.sh", "runtime": "shell",
		"permissions": []any{"exec"},
		"tests":       []any{map[string]any{"args": map[string]any{}, "expect_substr": "hi"}},
	}
	res, err := tools.Run(context.Background(), "forge_tool", map[string]any{
		"manifest": good, "script": "#!/bin/sh\necho hi\n",
	})
	if err != nil {
		t.Fatalf("good forge failed: %v (%s)", err, res.Output)
	}
	if !strings.Contains(res.Output, "restricted") {
		t.Fatalf("expected restricted tier disclosure: %s", res.Output)
	}
	ct, ok := tools.LookupCustom("oktool")
	if !ok {
		t.Fatal("oktool not registered")
	}
	// Approve → tier flips; change source hash → approval invalid.
	h := DirContentHash(ct.Dir, ct.Manifest)
	tools.SetApproved("oktool", h, true)
	if !tools.IsApproved("oktool", h) {
		t.Fatal("approval not recorded")
	}
	out, err := tools.Run(context.Background(), "oktool", map[string]any{})
	if err != nil {
		t.Fatalf("call failed: %v", err)
	}
	if strings.Contains(out.Output, "restricted (unapproved)") {
		t.Fatalf("approved tool must not show restricted tier: %s", out.Output)
	}
}

func TestInvokeAndCouncilUnwiredHonest(t *testing.T) {
	tools := &Tools{DataDir: t.TempDir()}
	if _, err := tools.Run(context.Background(), "invoke_model", map[string]any{"prompt": "hi"}); err == nil {
		t.Fatal("invoke_model must fail honestly when router unwired")
	}
	if _, err := tools.Run(context.Background(), "council_review", map[string]any{"question": "q"}); err == nil {
		t.Fatal("council_review must fail honestly when router unwired")
	}
}

func TestFileToolsJail(t *testing.T) {
	tools := &Tools{DataDir: t.TempDir()}
	if _, err := tools.Run(context.Background(), "file_write", map[string]any{"path": "../evil.txt", "content": "x"}); err == nil {
		t.Fatal("escape attempt must fail")
	}
	if _, err := tools.Run(context.Background(), "file_write", map[string]any{"path": "a/b.txt", "content": "hello"}); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	out, err := tools.Run(context.Background(), "file_read", map[string]any{"path": "a/b.txt"})
	if err != nil || out.Output != "hello" {
		t.Fatalf("read = %q err=%v", out.Output, err)
	}
}
