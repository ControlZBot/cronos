package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"cognos/internal/config"
	"cognos/internal/device"
	"cognos/internal/store"
)

// Integration tests against a real loopback server: health/token gate,
// heuristic SSE chat, process supervisor lifecycle, PTY echo round-trip.

func newTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Addr:     "127.0.0.1:0",
		DataDir:  dir,
		DBPath:   filepath.Join(dir, "cognos.db"),
		Token:    "test-token",
		LogLevel: "info",
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.SQL().Close() })
	srv, err := NewServer(cfg, db, device.New())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler(http.NotFoundHandler()))
	t.Cleanup(ts.Close)
	return ts, cfg.Token
}

func doReq(t *testing.T, method, url, token string, body io.Reader) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func jsonBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return strings.NewReader(string(b))
}

func TestHealthAndTokenGate(t *testing.T) {
	ts, tok := newTestServer(t)
	code, _ := doReq(t, "GET", ts.URL+"/api/v1/health", "", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("no-token health = %d, want 401", code)
	}
	code, body := doReq(t, "GET", ts.URL+"/api/v1/health", tok, nil)
	if code != 200 || !strings.Contains(string(body), `"db":true`) {
		t.Fatalf("health = %d %s", code, body)
	}
	code, body = doReq(t, "GET", ts.URL+"/api/v1/stats", tok, nil)
	if code != 200 || !strings.Contains(string(body), `"chunks"`) {
		t.Fatalf("stats = %d %s", code, body)
	}
}

func TestHeuristicChatSSE(t *testing.T) {
	ts, tok := newTestServer(t)
	code, body := doReq(t, "POST", ts.URL+"/api/v1/chat", tok,
		jsonBody(map[string]any{"message": "hello cognos, device status please"}))
	if code != 200 {
		t.Fatalf("chat = %d %s", code, body)
	}
	s := string(body)
	for _, want := range []string{"event: trace_partial", "event: delta", "event: done", `"heuristic":true`, `"tool_search"`, "Heuristic mode"} {
		if !strings.Contains(s, want) {
			t.Fatalf("SSE missing %q:\n%s", want, s)
		}
	}
}

func TestSupervisorLifecycle(t *testing.T) {
	ts, tok := newTestServer(t)
	code, body := doReq(t, "POST", ts.URL+"/api/v1/processes", tok, jsonBody(map[string]any{
		"name": "echoer", "command": "/bin/sh", "args": []string{"-c", "echo supervisor-ok"},
		"restart_policy": "never",
	}))
	if code != 201 {
		t.Fatalf("spawn = %d %s", code, body)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID == 0 {
		t.Fatalf("spawn response: %s err=%v", body, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	var logs string
	for time.Now().Before(deadline) {
		code, lb := doReq(t, "GET", ts.URL+"/api/v1/processes/"+strconv.FormatInt(created.ID, 10)+"/logs", tok, nil)
		if code == 200 {
			var lr struct {
				Log string `json:"log"`
			}
			_ = json.Unmarshal(lb, &lr)
			logs = lr.Log
			if strings.Contains(logs, "supervisor-ok") {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("supervisor log never contained marker: %q", logs)
}

func TestPTYEchoRoundTrip(t *testing.T) {
	ts, tok := newTestServer(t)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/ws/pty?token=" + tok
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("pty dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	// Distinct output marker (not present in the typed line) proves execution.
	if err := conn.WriteMessage(websocket.TextMessage, []byte("printf 'pty-%s-ok\\n' cognos\n")); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for !strings.Contains(out.String(), "pty-cognos-ok") {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("pty read: %v (got %q)", err, out.String())
		}
		out.Write(msg)
	}
}
