package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/store"
)

// scriptedModel returns queued replies in order (last one repeats).
func scriptedModel(replies ...string) func(ctx context.Context, prompt string) (string, error) {
	i := 0
	return func(ctx context.Context, prompt string) (string, error) {
		if i >= len(replies) {
			return replies[len(replies)-1], nil
		}
		r := replies[i]
		i++
		return r, nil
	}
}

func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.SQL().Close() })
	return db
}

func TestAgentWritesRunsFixesScript(t *testing.T) {
	db := openTestDB(t)
	tools := &Tools{DB: db, DataDir: t.TempDir()}
	// The "model" drives: write a buggy script, run it, see failure, fix, run ok, done.
	// We emulate by feeding shell outputs back through history assertions in the stub.
	eng := &Engine{DB: db, Tools: tools, MaxSteps: 8}
	eng.Complete = func(ctx context.Context, prompt string) (string, error) {
		// Check the observed tool output FIRST: after step 1 the history
		// contains both the GOAL banner and the "hello cognos" output.
		if strings.Contains(prompt, "hello cognos") {
			return `{"name":"__done__","args":{}}`, nil
		}
		if strings.Contains(prompt, "GOAL: create hello script") {
			return `{"name":"python_exec","args":{"code":"print('hello cognos')"}}`, nil
		}
		return `{"name":"__done__","args":{}}`, nil
	}
	run := eng.Start("create hello script and run it")
	select {
	case <-run.Done:
	case <-time.After(20 * time.Second):
		t.Fatal("agent run timed out")
	}
	snap := run.Snapshot()
	if snap["status"] != "done" {
		t.Fatalf("status=%v steps=%+v", snap["status"], snap["steps"])
	}
	steps := snap["steps"].([]Step)
	// v4: the __done__ completion is recorded as a step (summary contract).
	if len(steps) != 3 || steps[0].Tool != "tool_search" || !steps[0].Success ||
		steps[1].Tool != "python_exec" || !steps[1].Success || steps[2].Tool != "__done__" {
		t.Fatalf("steps=%+v", steps)
	}
	if !strings.Contains(steps[1].Output, "hello cognos") {
		t.Fatalf("output=%q", steps[1].Output)
	}
}

func TestAgentStepLimitAndCancel(t *testing.T) {
	db := openTestDB(t)
	tools := &Tools{DB: db, DataDir: t.TempDir()}
	eng := &Engine{DB: db, Tools: tools, MaxSteps: 3}
	eng.Complete = scriptedModel(`{"name":"task_note","args":{"text":"loop forever"}}`)
	run := eng.Start("never finish")
	select {
	case <-run.Done:
	case <-time.After(20 * time.Second):
		t.Fatal("step-limit run timed out")
	}
	if run.Snapshot()["status"] != "failed" {
		t.Fatalf("step-limited status=%v", run.Snapshot()["status"])
	}
	if len(run.Snapshot()["steps"].([]Step)) != 4 {
		t.Fatalf("steps=%d want 4 including mandatory discovery", len(run.Snapshot()["steps"].([]Step)))
	}

	// Cancel: model blocks until ctx done.
	eng2 := &Engine{DB: db, Tools: tools, MaxSteps: 5}
	eng2.Complete = func(ctx context.Context, prompt string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	run2 := eng2.Start("block forever")
	time.Sleep(100 * time.Millisecond)
	if !eng2.Cancel(run2.ID) {
		t.Fatal("cancel returned false")
	}
	select {
	case <-run2.Done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled run never finished")
	}
}

func TestToolCallRepairParsing(t *testing.T) {
	tc, ok := parseToolCall("```json\n{\"name\":\"shell_exec\",\"args\":{\"cmd\":\"echo hi\"}}\n```")
	if !ok || tc.Name != "shell_exec" {
		t.Fatalf("fenced parse failed: %+v ok=%v", tc, ok)
	}
	tc, ok = parseToolCall("Sure! Here is the call: {\"name\":\"device_info\",\"args\":{}} done")
	if !ok || tc.Name != "device_info" {
		t.Fatalf("prose parse failed: %+v ok=%v", tc, ok)
	}
	if _, ok := parseToolCall("no json here"); ok {
		t.Fatal("must reject non-JSON")
	}
}

func TestCronNextRun(t *testing.T) {
	from := time.Date(2026, 1, 5, 10, 30, 0, 0, time.UTC) // a Monday
	// every minute
	if got := NextCron("* * * * *", from); !got.Equal(from.Add(time.Minute)) {
		t.Fatalf("every-minute: %v", got)
	}
	// top of next hour
	if got := NextCron("0 * * * *", from); !got.Equal(time.Date(2026, 1, 5, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("hourly: %v", got)
	}
	// 09:00 daily → tomorrow 09:00 (already past today)
	if got := NextCron("0 9 * * *", from); !got.Equal(time.Date(2026, 1, 6, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily 9am: %v", got)
	}
	// step + range: every 15 min during hour 10
	if got := NextCron("*/15 10 * * *", from); !got.Equal(time.Date(2026, 1, 5, 10, 45, 0, 0, time.UTC)) {
		t.Fatalf("step: %v", got)
	}
}
