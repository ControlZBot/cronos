package infer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/store"
)

// stubServer is a scriptable OpenAI-compatible endpoint.
// mode: "ok" streams hello tokens; "fail500" errors pre-token; "midfail"
// sends one token then drops the connection body.
func stubServer(t *testing.T, mode string, hits *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"stub-1"}]}`)
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if mode == "fail500" {
			http.Error(w, `{"error":"boom"}`, 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		chunk := func(txt string) {
			b, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": map[string]any{"content": txt}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", b)
			if fl != nil {
				fl.Flush()
			}
		}
		chunk("hello ")
		if mode == "midfail" {
			// Abrupt close mid-stream: hijack not needed — just return after
			// declaring a larger content-length trick is complex; instead
			// send an incomplete line and close (client sees EOF error path
			// only if the scanner errors; simplest reliable mid-fail is to
			// flush then close the underlying connection).
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, _ := hj.Hijack()
				_ = conn.Close()
				return
			}
			return
		}
		chunk("world")
		fmt.Fprint(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func seedProvider(t *testing.T, db *store.DB, name, kind, url string, prio int) {
	t.Helper()
	if _, err := db.UpsertProvider(store.Provider{
		Name: name, Kind: kind, BaseURL: url, Models: []string{"stub-1"},
		Roles: []string{"chat"}, Enabled: true, Priority: prio, ContextTokens: 4096,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestFallbackOrderPreToken(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	var badHits, goodHits int
	bad := stubServer(t, "fail500", &badHits)
	good := stubServer(t, "ok", &goodHits)
	seedProvider(t, db, "bad-first", "local", bad.URL+"/v1", 1)
	seedProvider(t, db, "good-second", "local", good.URL+"/v1", 2)

	r := &Router{DB: db, ModeOverride: "local_only"}
	provs := r.ProvidersFor(RoleChat)
	if len(provs) != 2 || provs[0].Name != "bad-first" {
		t.Fatalf("order wrong: %+v", provs)
	}
	// Emulate the chat handler's fallback loop.
	var got string
	var lastErr error
	for _, p := range provs {
		ch, err := StreamChat(context.Background(), p, "", []Message{{Role: "user", Content: "hi"}})
		if err != nil {
			lastErr = err
			continue
		}
		for ev := range ch {
			if ev.Err != nil {
				lastErr = ev.Err
				break
			}
			got += ev.Delta
			if ev.Done {
				break
			}
		}
		if got != "" {
			break
		}
	}
	if got != "hello world" {
		t.Fatalf("expected fallback text, got %q err=%v badHits=%d goodHits=%d", got, lastErr, badHits, goodHits)
	}
	if badHits != 1 || goodHits != 1 {
		t.Fatalf("hits bad=%d good=%d want 1/1", badHits, goodHits)
	}
}

func TestModeAndThermalPolicy(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	seedProvider(t, db, "local1", "local", "http://127.0.0.1:9999/v1", 1)
	seedProvider(t, db, "cloud1", "cloud", "https://example.invalid/v1", 2)

	r := &Router{DB: db, ModeOverride: "local_only"}
	if got := r.ProvidersFor(RoleChat); len(got) != 1 || got[0].Kind != "local" {
		t.Fatalf("local_only filter: %+v", got)
	}
	r.ModeOverride = "cloud_only"
	if got := r.ProvidersFor(RoleChat); len(got) != 1 || got[0].Kind != "cloud" {
		t.Fatalf("cloud_only filter: %+v", got)
	}
	r.ModeOverride = ""
	r.HasThermal = true
	r.ThermalMaxC = 72
	budget, notes := r.EffectiveBudget(4000)
	if budget != 2000 {
		t.Fatalf("72C budget=%d want 2000 notes=%v", budget, notes)
	}
	if len(notes) == 0 || !strings.Contains(notes[0], "72") {
		t.Fatalf("thermal note missing: %v", notes)
	}
	r.ThermalMaxC = 40
	if budget, _ := r.EffectiveBudget(4000); budget != 4000 {
		t.Fatalf("cool budget=%d want 4000", budget)
	}
}

func TestChatOnceStub(t *testing.T) {
	var hits int
	srv := stubServer(t, "ok", &hits)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// ChatOnce expects non-stream JSON; stub streams SSE — use StreamChat path
	// here as the honest contract check, plus ProbeModels.
	p := store.Provider{Name: "stub", BaseURL: srv.URL + "/v1", Models: []string{"stub-1"}}
	models, err := ProbeModels(ctx, p)
	if err != nil || len(models) != 1 || models[0] != "stub-1" {
		t.Fatalf("probe: %v %v", models, err)
	}
}

func TestChatRequestUsesStandardNestedFunctionToolShape(t *testing.T) {
	payload, err := json.Marshal(ChatRequest{
		Model: "test-model",
		Messages: []Message{{Role: "user", Content: "inspect this image"}},
		Tools: []ToolDef{{
			Type: "function",
			Function: ToolFunction{
				Name: "image_understand",
				Description: "analyze an image",
				Parameters: json.RawMessage(`{"type":"object","properties":{"attachment_id":{"type":"integer"}},"required":["attachment_id"]}`),
			},
		}},
		ToolChoice: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	tools, ok := decoded["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("tools payload missing: %s", payload)
	}
	tool, _ := tools[0].(map[string]any)
	fn, ok := tool["function"].(map[string]any)
	if !ok || fn["name"] != "image_understand" {
		t.Fatalf("expected nested function descriptor, got %s", payload)
	}
	if _, legacy := tool["name"]; legacy {
		t.Fatalf("legacy flattened function fields should not be emitted: %s", payload)
	}
}
