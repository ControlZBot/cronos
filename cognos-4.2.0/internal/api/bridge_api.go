// v3.1 device bridge + share ingest: the Android wrapper (MainActivity)
// serves a loopback bridge (calendar/contacts) and forwards share intents
// here (ACTION_SEND). When the wrapper isn't running, tools fail honestly.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"cognos/internal/automation"
	"cognos/internal/ingest"
)

// bridgeURL is the wrapper's loopback endpoint (override via settings/env).
func (s *Server) bridgeURL() string {
	if v, ok := s.DB.GetSetting("bridge_url"); ok && strings.Trim(v, `" `) != "" {
		return strings.Trim(v, bundleTrims)
	}
	if v := os.Getenv("COGNOS_BRIDGE_URL"); v != "" {
		return v
	}
	return "http://127.0.0.1:18081/bridge"
}

const bundleTrims = "\"' "

// callBridge POSTs op+args to the wrapper bridge.
func (s *Server) callBridge(ctx context.Context, op string, args map[string]any) (map[string]any, error) {
	payload, _ := json.Marshal(map[string]any{"op": op, "args": args})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.bridgeURL(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("device bridge unreachable (%s) — open the cognos Android app: %w", s.bridgeURL(), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bridge %s: %s %s", op, resp.Status, strings.TrimSpace(string(body)))
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("bridge bad response: %w", err)
	}
	return out, nil
}

// wireBridgeFn attaches the bridge to the agent tools once (idempotent-ish).
func (s *Server) wireBridgeFn() {
	if s.Agent != nil && s.Agent.Tools != nil && s.Agent.Tools.DeviceBridgeFn == nil {
		s.Agent.Tools.DeviceBridgeFn = s.callBridge
	}
}

// shareIngest POST /api/v1/share/ingest {text?, url?, title?}
// The wrapper forwards ACTION_SEND payloads here; in PRoot, ANY local client
// (Termux share scripts, curl) can use the same endpoint.
func (s *Server) shareIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		Text  string `json:"text"`
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	title := body.Title
	if title == "" {
		title = "shared"
	}
	// URL share → fetch+ingest; text → straight into memory.
	if body.URL != "" && body.Text == "" {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		n, err := ingest.IngestURL(ctx, s.DB, body.URL, s.embedder())
		if err != nil {
			writeErr(w, 502, "ingest_error", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "kind": "url", "chunks": n})
		return
	}
	text := body.Text
	if text == "" && body.URL != "" {
		text = body.URL
	}
	if strings.TrimSpace(text) == "" {
		writeErr(w, 400, "empty_share", "nothing to ingest")
		return
	}
	n, err := s.ingestText(title, "share", text)
	if err != nil {
		writeErr(w, 500, "ingest_error", err.Error())
		return
	}
	s.fireAutoEvent(automation.Event{Kind: "ingest_done", Detail: map[string]any{"source": "share", "chunks": n}})
	writeJSON(w, 200, map[string]any{"ok": true, "kind": "text", "chunks": n})
}

// bridgeStatus GET /api/v1/bridge/status — probe the wrapper bridge.
func (s *Server) bridgeStatus(w http.ResponseWriter, r *http.Request) {
	out, err := s.callBridge(r.Context(), "ping", map[string]any{})
	if err != nil {
		writeJSON(w, 200, map[string]any{"available": false, "error": err.Error(), "bridge_url": s.bridgeURL()})
		return
	}
	writeJSON(w, 200, map[string]any{"available": true, "bridge_url": s.bridgeURL(), "detail": out})
}
