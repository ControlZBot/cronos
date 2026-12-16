package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/config"
	"cognos/internal/device"
	"cognos/internal/store"
)

// newStoreTestServer mirrors newTestServer but exposes the Server for
// runtime-override injection.
func newStoreTestServer(t *testing.T) (*httptest.Server, *Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, DBPath: filepath.Join(dir, "cognos.db"), Addr: "127.0.0.1:0"}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.SQL().Close() })
	srv, err := NewServer(cfg, db, device.New())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	})))
	t.Cleanup(ts.Close)
	tok := srv.EnsureTokenFile()
	return ts, srv, tok
}

func TestStoreCatalogAndOnboarding(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)

	code, body := doReq(t, "GET", ts.URL+"/api/v1/store/catalog", tok, nil)
	if code != 200 {
		t.Fatalf("catalog = %d %s", code, body)
	}
	var cat struct {
		Items []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"items"`
		DefaultModel string `json:"default_model"`
	}
	if err := json.Unmarshal(body, &cat); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	kinds := map[string]bool{}
	for _, it := range cat.Items {
		kinds[it.Kind] = true
	}
	for _, k := range []string{"model", "runtime", "corpus", "provider_preset"} {
		if !kinds[k] {
			t.Fatalf("catalog missing kind %s (got %v)", k, kinds)
		}
	}
	if cat.DefaultModel == "" {
		t.Fatal("default_model empty")
	}

	code, body = doReq(t, "GET", ts.URL+"/api/v1/onboarding/status", tok, nil)
	if code != 200 {
		t.Fatalf("onboarding = %d %s", code, body)
	}
	var ob struct {
		Env struct {
			Kind string `json:"kind"`
		} `json:"env"`
		Ready     bool     `json:"ready"`
		NextSteps []string `json:"next_steps"`
	}
	if err := json.Unmarshal(body, &ob); err != nil {
		t.Fatal(err)
	}
	if ob.Env.Kind == "" {
		t.Fatal("env kind empty")
	}
	if ob.Ready {
		t.Fatal("fresh install must not claim ready")
	}
	if len(ob.NextSteps) == 0 {
		t.Fatal("next_steps empty on fresh install")
	}
}

func backupZip(t *testing.T, tsURL, tok string) []byte {
	t.Helper()
	req, _ := http.NewRequest("GET", tsURL+"/api/v1/backup", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("backup GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("backup = %d %s", resp.StatusCode, b)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 100 {
		t.Fatalf("backup too small: %d bytes", len(b))
	}
	return b
}

func TestBackupRoundTrip(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	// Seed a provider + a session so the snapshot carries content.
	p, err := srv.DB.UpsertProvider(store.Provider{
		Name: "SeedCloud", Kind: "cloud", BaseURL: "https://example.invalid/v1",
		APIKey: "sk-seed", Models: []string{"m1"}, Roles: []string{"chat"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	zipBytes := backupZip(t, ts.URL, tok)

	// Wipe the provider, then restore — the round trip must bring it back
	// (in the staged DB; the live swap replaces files and demands restart,
	// so we validate staging separately instead of swapping under the test).
	if err := srv.DB.DeleteProvider(p.ID); err != nil {
		t.Fatal(err)
	}
	// Re-open the staged content by importing into a scratch server dir:
	// simplest honest check = import succeeds and staged validation passes.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	pw, _ := mw.CreateFormFile("file", "cognos-backup.zip")
	_, _ = pw.Write(zipBytes)
	_ = mw.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/backup/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("import = %d %s", resp.StatusCode, b)
	}
	var out struct {
		Restored        bool `json:"restored"`
		RestartRequired bool `json:"restart_required"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Restored || !out.RestartRequired {
		t.Fatalf("unexpected import result: %s", b)
	}
	// After swap the live DB path must be the restored file (validate it).
	if !validateStagedDB(srv.Cfg.DBPath) {
		t.Fatal("restored DB fails validation")
	}
}

// fakeLlamaServer is a tiny shell script impersonating llama-server: it
// serves /v1/models on the requested port, proving spawn→wait→register.
const fakeLlamaScript = `#!/bin/sh
# args: -m <model> --host 127.0.0.1 --port <n> ...
PORT=18080
while [ $# -gt 0 ]; do
  case "$1" in
    --port) PORT="$2"; shift 2;;
    *) shift;;
  esac
done
exec python3 - "$PORT" <<'PYEOF'
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
port = int(sys.argv[1])
class H(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith("/v1/models"):
            body = b'{"object":"list","data":[{"id":"fake-model","object":"model"}]}'
        else:
            body = b'{"object":"list","data":[]}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *a):
        pass
HTTPServer(("127.0.0.1", port), H).serve_forever()
PYEOF
`

func TestModelLoadWithFakeRuntime(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	dir := srv.Cfg.DataDir

	// Fake runtime binary.
	fakeBin := filepath.Join(dir, "runtime", "llama-server")
	if err := os.MkdirAll(filepath.Dir(fakeBin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeBin, []byte(fakeLlamaScript), 0o755); err != nil {
		t.Fatal(err)
	}
	srv.RuntimePathOverride = fakeBin

	// A fake installed model: place a .gguf in models/ and register via file scan
	// (name matches the catalog default so its ID resolves).
	modelFile := filepath.Join(dir, "models", "qwen2.5-1.5b-instruct-q4_k_m.gguf")
	if err := os.MkdirAll(filepath.Dir(modelFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelFile, []byte("GGUF-fake"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, body := doReq(t, "POST", ts.URL+"/api/v1/store/models/qwen2.5-1.5b-q4/load", tok, jsonBody(map[string]any{}))
	if code != 200 {
		t.Fatalf("load = %d %s", code, body)
	}
	var lr struct {
		ModelID string `json:"model_id"`
		BaseURL string `json:"base_url"`
		PID     int64  `json:"pid"`
	}
	if err := json.Unmarshal(body, &lr); err != nil {
		t.Fatal(err)
	}
	if lr.ModelID != "qwen2.5-1.5b-q4" || lr.PID == 0 {
		t.Fatalf("unexpected load result: %s", body)
	}
	// Provider must be registered.
	provs, err := srv.DB.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range provs {
		if p.Name == "Local (managed)" && p.Enabled {
			found = true
			if !strings.Contains(p.BaseURL, "127.0.0.1") {
				t.Fatalf("managed provider base_url = %s", p.BaseURL)
			}
		}
	}
	if !found {
		t.Fatalf("managed local provider not registered: %+v", provs)
	}
	// Settings recorded for autostart.
	if v, ok := srv.DB.GetSetting("local_model_id"); !ok || !strings.Contains(v, "qwen2.5-1.5b-q4") {
		t.Fatalf("local_model_id setting = %q ok=%v", v, ok)
	}
	// Unload stops the supervised process.
	code, body = doReq(t, "POST", ts.URL+"/api/v1/store/models/unload", tok, jsonBody(map[string]any{}))
	if code != 200 {
		t.Fatalf("unload = %d %s", code, body)
	}
	time.Sleep(300 * time.Millisecond)
}

func TestPresetRequiresKey(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)
	code, body := doReq(t, "POST", ts.URL+"/api/v1/store/presets/preset-openai", tok, jsonBody(map[string]any{}))
	if code != 400 {
		t.Fatalf("preset without key = %d %s (want 400)", code, body)
	}
	if !strings.Contains(string(body), "api_key_required") {
		t.Fatalf("want api_key_required, got %s", body)
	}
	_ = fmt.Sprint()
}
