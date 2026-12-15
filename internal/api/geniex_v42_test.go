package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cognos/internal/config"
	"cognos/internal/store"
)

// newGeniexTestServer builds a minimal Server backed by a temp DB.
func newGeniexTestServer(t *testing.T) *Server {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &Server{DB: db, Cfg: &config.Config{DataDir: t.TempDir()}}
}

// fakeBridge serves the GenieXBridge.kt /health shape.
func fakeBridge(t *testing.T, health map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(health)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func probeBody(t *testing.T, srv *Server, baseURL string) map[string]any {
	t.Helper()
	body := `{}`
	if baseURL != "" {
		b, _ := json.Marshal(map[string]string{"base_url": baseURL})
		body = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/geniex/probe", strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.geniexProbeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("probe status %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("probe body not JSON: %v (%s)", err, rec.Body.String())
	}
	return out
}

func TestGeniexProbeNoModelRegistersNothing(t *testing.T) {
	srv := newGeniexTestServer(t)
	bridge := fakeBridge(t, map[string]any{
		"ok": true, "bridge": "cognos-geniex", "sdk_version": "0.13.0",
		"model_loaded": false, "port": 18082,
	})
	out := probeBody(t, srv, bridge.URL)
	if out["detected"] != true || out["provider_registered"] != false {
		t.Fatalf("alive/no-model: %v", out)
	}
	provs, _ := srv.DB.ListProviders()
	for _, p := range provs {
		if p.Name == geniexProviderName {
			t.Fatalf("provider must NOT be registered without a model: %+v", p)
		}
	}
	st := srv.geniexStatusForProfile()
	if st["detected"] != true || st["model_loaded"] != false {
		t.Fatalf("cached status: %v", st)
	}
}

func TestGeniexProbeWithModelRegistersProvider(t *testing.T) {
	srv := newGeniexTestServer(t)
	bridge := fakeBridge(t, map[string]any{
		"ok": true, "bridge": "cognos-geniex", "sdk_version": "0.13.0",
		"model_loaded": true, "model": "qwen3-0.6b-q4_0.gguf",
		"runtime": "llama_cpp", "compute_unit": "npu", "chipset": "SM8750", "port": 18082,
	})
	out := probeBody(t, srv, bridge.URL)
	if out["detected"] != true || out["provider_registered"] != true {
		t.Fatalf("alive/model: %v", out)
	}
	provs, _ := srv.DB.ListProviders()
	var found *store.Provider
	for i := range provs {
		if provs[i].Name == geniexProviderName {
			found = &provs[i]
		}
	}
	if found == nil {
		t.Fatal("geniex provider not registered")
	}
	if !found.Enabled || found.Kind != "local" {
		t.Fatalf("bad provider flags: %+v", found)
	}
	if len(found.Models) != 1 || found.Models[0] != "qwen3-0.6b-q4_0.gguf" {
		t.Fatalf("provider models: %v", found.Models)
	}
	if found.BaseURL != bridge.URL+"/v1" {
		t.Fatalf("provider base_url %q want %q", found.BaseURL, bridge.URL+"/v1")
	}
	// Idempotent: a second probe updates in place, still one provider.
	probeBody(t, srv, bridge.URL)
	provs2, _ := srv.DB.ListProviders()
	n := 0
	for _, p := range provs2 {
		if p.Name == geniexProviderName {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want exactly 1 geniex provider after re-probe, got %d", n)
	}
}

func TestGeniexProbeDeadBridgeHonest(t *testing.T) {
	srv := newGeniexTestServer(t)
	// Port with nothing listening.
	out := probeBody(t, srv, "http://127.0.0.1:1")
	if out["detected"] != false || out["probed"] != true {
		t.Fatalf("dead bridge: %v", out)
	}
	if out["error"] == nil || out["error"] == "" {
		t.Fatalf("dead bridge must carry an error: %v", out)
	}
	provs, _ := srv.DB.ListProviders()
	if len(provs) != 0 {
		t.Fatalf("no providers may exist after dead probe: %v", provs)
	}
	st := srv.geniexStatusForProfile()
	if st["detected"] != false {
		t.Fatalf("cached status must stay honest: %v", st)
	}
}

func TestGeniexProbeMethodGate(t *testing.T) {
	srv := newGeniexTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/geniex/probe", nil)
	rec := httptest.NewRecorder()
	srv.geniexProbeHTTP(rec, req)
	if rec.Code != 405 {
		t.Fatalf("GET must be 405, got %d", rec.Code)
	}
}
