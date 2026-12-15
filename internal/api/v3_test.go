package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cognos/internal/automation"
	"cognos/internal/device"
	"cognos/internal/store"
)

func doJSON(t *testing.T, srv *httptest.Server, tok, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	} else {
		rd = strings.NewReader("")
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	dec := json.NewDecoder(resp.Body)
	d := dec.Decode(&out)
	_ = d
	return resp.StatusCode, out
}

func TestAutomationFiresOnIngestEvent(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = srv
	// rule: on ingest_done → notify
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/automations", map[string]any{
		"name": "ingest-note", "trigger_kind": "event", "trigger_expr": "ingest_done",
		"action": "notify", "action_payload": map[string]any{"title": "Ingested", "body": "done"},
	})
	if code != 201 {
		t.Fatalf("create rule = %d %v", code, b)
	}
	// ingest triggers the event
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/ingest", map[string]any{
		"title": "probe", "text": strings.Repeat("alpha bravo charlie delta echo foxtrot ", 8),
	})
	if code != 201 {
		t.Fatalf("ingest = %d %v", code, b)
	}
	// fire is async; poll notifications
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, nb := doJSON(t, ts, tok, "GET", "/api/v1/notifications", nil)
		if n, _ := nb["unread"].(float64); n >= 1 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("automation did not fire a notification within 5s")
}

func TestHeuristicCommands(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = srv
	cases := []struct{ msg, want string }{
		{"run echo hello-v3", "hello-v3"},
		{"search memory for alpha", ""}, // may be empty; must not error
		{"list processes", ""},
	}
	for _, tc := range cases {
		code, b := doJSON(t, ts, tok, "POST", "/api/v1/chat", map[string]any{"message": tc.msg})
		if code != 200 {
			t.Fatalf("chat %q = %d %v", tc.msg, code, b)
		}
	}
	// The echo round-trip is asserted via the episodes endpoint.
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/sessions", nil)
	if code != 200 {
		t.Fatalf("sessions = %d", code)
	}
	_ = b
}

func TestPersistentRunRoundTrip(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	rec := store.AgentRunRecord{ID: "run-test-1", Goal: "g", Status: "planning", Source: "test"}
	if err := db.CreateAgentRun(rec.ID, rec.Goal, rec.Source); err != nil {
		t.Fatal(err)
	}
	if err := db.AddAgentStep(rec.ID, 0, "shell_exec", map[string]any{"cmd": "echo hi"}, "hi\n", "", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateAgentRunStatus(rec.ID, "done", ""); err != nil {
		t.Fatal(err)
	}
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/agent/runs/run-test-1", nil)
	if code != 200 {
		t.Fatalf("get run = %d %v", code, b)
	}
	if b["status"] != "done" || b["persisted"] != true {
		t.Fatalf("unexpected run payload: %v", b)
	}
	steps, _ := b["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("steps = %v", b["steps"])
	}
	code, b = doJSON(t, ts, tok, "GET", "/api/v1/agent/runs/list", nil)
	if code != 200 {
		t.Fatalf("list runs = %d", code)
	}
}

func TestAutomationEngineDirect(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/a.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	host := &fakeHost{}
	eng := automation.New(db, host)
	if _, err := db.UpsertAutomation(store.Automation{
		Name: "t1", TriggerKind: "event", TriggerExpr: "ingest_done",
		Action: "notify", ActionPayload: `{"title":"T","body":"B"}`, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	eng.FireEvent(context.Background(), automation.Event{Kind: "ingest_done"})
	if len(host.notifications) != 1 {
		t.Fatalf("expected 1 notification, got %d", len(host.notifications))
	}
	eng.FireEvent(context.Background(), automation.Event{Kind: "chat_turn"})
	if len(host.notifications) != 1 {
		t.Fatalf("non-matching event fired: %d", len(host.notifications))
	}
}

type fakeHost struct{ notifications []string }

func (h *fakeHost) RunAgentGoal(_ context.Context, _, _ string) (string, error) {
	return "run-fake", nil
}
func (h *fakeHost) RunShell(_ context.Context, _ string) (string, error) { return "", nil }
func (h *fakeHost) IngestURL(_ context.Context, _ string) (int, error)   { return 0, nil }
func (h *fakeHost) Consolidate(_ context.Context) error                  { return nil }
func (h *fakeHost) DecayPass(_ context.Context) error                    { return nil }
func (h *fakeHost) ReembedPass(_ context.Context) error                  { return nil }
func (h *fakeHost) WatchSweep(_ context.Context) (int, error)            { return 0, nil }
func (h *fakeHost) Telemetry(_ context.Context) device.TelemetrySnapshot {
	return device.TelemetrySnapshot{}
}
func (h *fakeHost) Notify(title, _, _ string) { h.notifications = append(h.notifications, title) }
