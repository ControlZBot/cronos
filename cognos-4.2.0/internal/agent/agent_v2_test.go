package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// scriptedComplete returns queued replies in order (last one repeats).
func scriptedComplete(replies ...string) func(ctx context.Context, prompt string) (string, error) {
	i := 0
	return func(_ context.Context, _ string) (string, error) {
		if i >= len(replies) {
			return replies[len(replies)-1], nil
		}
		r := replies[i]
		i++
		return r, nil
	}
}

func waitDone(t *testing.T, r *Run, timeout time.Duration) {
	t.Helper()
	select {
	case <-r.Done:
	case <-time.After(timeout):
		t.Fatalf("run did not finish in %v (status=%s)", timeout, r.Status)
	}
}

func TestPlanApprovalGate(t *testing.T) {
	eng := &Engine{Tools: &Tools{}, MaxSteps: 6, Complete: scriptedComplete(
		`{"name":"__plan__","args":{"steps":["echo hi","verify output"]}}`,
		`{"name":"shell_exec","args":{"cmd":"echo hi"}}`,
		`{"name":"__done__","args":{}}`,
	)}
	r := eng.StartOpts("say hi", "test", StartOptions{RequireApprove: true})
	// Must park in awaiting_approval.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		st := r.Status
		r.mu.Unlock()
		if st == "awaiting_approval" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.mu.Lock()
	st := r.Status
	plan := r.Plan
	r.mu.Unlock()
	if st != "awaiting_approval" {
		t.Fatalf("expected awaiting_approval, got %s (plan=%q)", st, plan)
	}
	if !strings.Contains(plan, "echo hi") {
		t.Fatalf("plan text lost: %q", plan)
	}
	if !eng.Approve(r.ID, true) {
		t.Fatal("Approve returned false while gated")
	}
	waitDone(t, r, 5*time.Second)
	r.mu.Lock()
	final := r.Status
	r.mu.Unlock()
	if final != "done" {
		t.Fatalf("final status = %s, want done", final)
	}
}

func TestPlanRejectionCancels(t *testing.T) {
	eng := &Engine{Tools: &Tools{}, MaxSteps: 4, Complete: scriptedComplete(
		`{"name":"__plan__","args":{"steps":["do thing"]}}`,
		`{"name":"__done__","args":{}}`,
	)}
	r := eng.StartOpts("risky", "test", StartOptions{RequireApprove: true})
	time.Sleep(300 * time.Millisecond)
	if !eng.Approve(r.ID, false) {
		t.Fatal("reject approve returned false")
	}
	waitDone(t, r, 5*time.Second)
	r.mu.Lock()
	final := r.Status
	r.mu.Unlock()
	if final != "cancelled" {
		t.Fatalf("final = %s, want cancelled", final)
	}
}

func TestBatchParallel(t *testing.T) {
	eng := &Engine{Tools: &Tools{}, MaxSteps: 4, Complete: scriptedComplete(
		`{"name":"__batch__","args":{"calls":[{"name":"shell_exec","args":{"cmd":"echo A"}},{"name":"shell_exec","args":{"cmd":"echo B"}},{"name":"shell_exec","args":{"cmd":"echo C"}}]}}`,
		`{"name":"__done__","args":{}}`,
	)}
	r := eng.StartOpts("batch echo", "test", StartOptions{})
	waitDone(t, r, 10*time.Second)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Status != "done" {
		t.Fatalf("status = %s", r.Status)
	}
	// 3 batch steps recorded (indices 0,1,2 from step 0).
	batchSteps := 0
	for _, s := range r.Steps {
		if s.Tool == "shell_exec" {
			batchSteps++
			if !s.Success {
				t.Fatalf("batch step failed: %s %s", s.Tool, s.Err)
			}
		}
	}
	if batchSteps != 3 {
		t.Fatalf("expected 3 batch steps, got %d (%+v)", batchSteps, r.Steps)
	}
}

func TestTokenBudgetFailsRun(t *testing.T) {
	eng := &Engine{Tools: &Tools{}, MaxSteps: 10, Complete: scriptedComplete(
		`{"name":"shell_exec","args":{"cmd":"echo loop"}}`,
	)}
	r := eng.StartOpts("loop forever", "test", StartOptions{TokenBudget: 50})
	waitDone(t, r, 10*time.Second)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Status != "failed" {
		t.Fatalf("status = %s, want failed (budget)", r.Status)
	}
	found := false
	for _, s := range r.Steps {
		if strings.Contains(s.Err, "token budget") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no budget step recorded: %+v", r.Steps)
	}
	_ = fmt.Sprintf
}
