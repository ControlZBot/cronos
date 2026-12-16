package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cognos/internal/store"
)

// ---- release pass: onboarding choices / catalog RAM / GGUF import ----

func TestOnboardingChosenModelInstall(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = srv
	// Empty body keeps legacy error surface (runtime start fails offline
	// but responds 202/500 with errors, never panics).
	code, body := doReq(t, "POST", ts.URL+"/api/v1/onboarding/install", tok, jsonBody(map[string]any{}))
	if code != 202 && code != 500 {
		t.Fatalf("install = %d %s", code, body)
	}
	// Chosen model id is honoured when present in catalog.
	code, body = doReq(t, "POST", ts.URL+"/api/v1/onboarding/install", tok,
		jsonBody(map[string]any{"model_id": "qwen2.5-3b-q4", "voice": "none"}))
	if code != 202 && code != 500 {
		t.Fatalf("chosen install = %d %s", code, body)
	}
	var ir struct {
		ModelJob string   `json:"model_job_id"`
		Errors   []string `json:"errors"`
	}
	_ = json.Unmarshal(body, &ir)
	if ir.ModelJob == "" && len(ir.Errors) == 0 {
		t.Fatalf("expected a job id or an error, got %s", body)
	}
	// Unknown model id surfaces an error, not a panic.
	code, body = doReq(t, "POST", ts.URL+"/api/v1/onboarding/install", tok,
		jsonBody(map[string]any{"model_id": "no-such-model-xyz"}))
	if !strings.Contains(string(body), "no-such-model-xyz") && code == 202 {
		t.Fatalf("unknown model not surfaced: %d %s", code, body)
	}
}

func TestCatalogEstRAM(t *testing.T) {
	ts, _, tok := newStoreTestServer(t)
	code, body := doReq(t, "GET", ts.URL+"/api/v1/store/catalog", tok, nil)
	if code != 200 {
		t.Fatalf("catalog = %d %s", code, body)
	}
	var cat struct {
		Items []struct {
			ID       string `json:"id"`
			EstRAMMB int64  `json:"est_ram_mb"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &cat); err != nil {
		t.Fatal(err)
	}
	for _, it := range cat.Items {
		if it.ID == "qwen2.5-7b-q4" && it.EstRAMMB < 4000 {
			t.Fatalf("7b est_ram too small: %d", it.EstRAMMB)
		}
		if it.ID == "qwen2.5-0.5b-q4" && (it.EstRAMMB <= 0 || it.EstRAMMB > 1000) {
			t.Fatalf("0.5b est_ram off: %d", it.EstRAMMB)
		}
	}
	if estRAMMBForParams("nope") != 0 || estRAMMBForParams("1.5B") <= 0 {
		t.Fatal("estRAMMBForParams broken")
	}
}

func TestModelImportAndLoad(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	dir := srv.Cfg.DataDir
	fakeBin := filepath.Join(dir, "runtime", "llama-server")
	_ = os.MkdirAll(filepath.Dir(fakeBin), 0o700)
	_ = os.WriteFile(fakeBin, []byte(fakeLlamaScript), 0o755)
	srv.RuntimePathOverride = fakeBin

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "my-abliterated-3b.gguf")
	_, _ = fw.Write([]byte("GGUF-fake-model-bytes"))
	_ = mw.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/store/models/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		t.Fatalf("import = %d %s", resp.StatusCode, b)
	}
	var ir struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
		SHA256   string `json:"sha256"`
	}
	if err := json.Unmarshal(b, &ir); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ir.ID, "file:") || ir.SHA256 == "" {
		t.Fatalf("bad import result: %s", b)
	}
	// Imported file loads through the existing modelLoad path.
	code, body := doReq(t, "POST", ts.URL+"/api/v1/store/models/"+ir.Filename+"/load", tok, jsonBody(map[string]any{}))
	if code != 200 {
		t.Fatalf("load imported = %d %s", code, body)
	}
	// Non-GGUF rejected honestly.
	var buf2 bytes.Buffer
	mw2 := multipart.NewWriter(&buf2)
	fw2, _ := mw2.CreateFormFile("file", "notes.txt")
	_, _ = fw2.Write([]byte("hi"))
	_ = mw2.Close()
	req2, _ := http.NewRequest("POST", ts.URL+"/api/v1/store/models/import", &buf2)
	req2.Header.Set("Content-Type", mw2.FormDataContentType())
	req2.Header.Set("Authorization", "Bearer "+tok)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 415 {
		t.Fatalf("non-gguf import = %d (want 415)", resp2.StatusCode)
	}
}

// ---- release pass: backup v2 round-trip + slip guard ----

func TestBackupV2IncludesAttachmentsAndWorkspace(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	dir := srv.Cfg.DataDir
	_ = os.MkdirAll(filepath.Join(dir, "attachments"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "attachments", "photo.jpg"), []byte("jpeg-bytes"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "workspace", "proj"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "workspace", "proj", "main.go"), []byte("package main"), 0o600)

	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/backup", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	zb, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("backup = %d err=%v", resp.StatusCode, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	var manifestJSON, dbBytes []byte
	for _, f := range zr.File {
		names[f.Name] = true
		if f.Name == "manifest.json" || f.Name == "cronos.db" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			if f.Name == "manifest.json" {
				manifestJSON = b
			} else {
				dbBytes = b
			}
		}
	}
	if !names["attachments/photo.jpg"] || !names["workspace/proj/main.go"] {
		t.Fatalf("backup missing v2 entries: %v", keysOfRel(names))
	}
	var man struct {
		Format         int              `json:"format"`
		ModelsIncluded bool             `json:"models_included"`
		Counts         map[string]int64 `json:"counts"`
	}
	if err := json.Unmarshal(manifestJSON, &man); err != nil {
		t.Fatal(err)
	}
	if man.Format != 2 || man.ModelsIncluded {
		t.Fatalf("manifest v2 wrong: format=%d models=%v", man.Format, man.ModelsIncluded)
	}
	if man.Counts["attachments"] != 1 || man.Counts["workspace_files"] != 1 {
		t.Fatalf("manifest counts wrong: %v", man.Counts)
	}
	// Slip guard: craft a zip with an escaping entry and import into a
	// fresh server — the escape target must never be written.
	ts2, srv2, tok2 := newStoreTestServer(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, _ := zw.Create("cronos.db")
	_, _ = w1.Write(dbBytes)
	w2, _ := zw.Create("attachments/../../evil.txt")
	_, _ = w2.Write([]byte("pwned"))
	_ = zw.Close()
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	fw, _ := mw.CreateFormFile("file", "backup.zip")
	_, _ = fw.Write(buf.Bytes())
	_ = mw.Close()
	req2, _ := http.NewRequest("POST", ts2.URL+"/api/v1/backup/import", &mbuf)
	req2.Header.Set("Content-Type", mw.FormDataContentType())
	req2.Header.Set("Authorization", "Bearer "+tok2)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	rb, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != 200 {
		t.Fatalf("slip import = %d %s", resp2.StatusCode, rb)
	}
	if !strings.Contains(string(rb), "\"entries_skipped\":1") {
		t.Fatalf("escape entry not counted as skipped: %s", rb)
	}
	if _, err := os.Stat(filepath.Join(srv2.Cfg.DataDir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("zip-slip wrote outside attachments root (err=%v)", err)
	}
}

func keysOfRel(m map[string]bool) []string {
	_ = m // helper retained for failure messages
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ---- release pass: recall blocks + onboarding allow-list ----

func TestRecallEndpointAndBlocks(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	dir := srv.Cfg.DataDir
	_ = os.MkdirAll(filepath.Join(dir, "attachments"), 0o700)
	sess, err := srv.DB.CreateSession("chat", "")
	if err != nil {
		t.Fatal(err)
	}
	epID, _ := srv.DB.AddEpisode(sess.ID, "user", "my portfolio project zip is attached here with the carbonara recipe notes", "", "", 0, 0, 0, nil, nil)
	// Index the turn (what consolidation does) + register the attachment
	// row (what upload does) so both recall sweeps can find it.
	_, _ = srv.DB.IndexEpisodeChunks(store.Episode{ID: epID, SessionID: sess.ID, Role: "user",
		Content: "my portfolio project zip is attached here with the carbonara recipe notes"}, nil)
	_, _ = srv.DB.AddAttachment(&store.Attachment{
		SessionID: sess.ID, EpisodeID: epID, Filename: "portfolio-site.zip",
		MediaType: "application/zip", Kind: "file", SizeBytes: 12345,
		SHA256: "seedhash", Path: filepath.Join(dir, "attachments", "portfolio-site.zip"),
	})
	code, body := doReq(t, "GET", ts.URL+"/api/v1/recall?q=portfolio+project", tok, nil)
	if code != 200 {
		t.Fatalf("recall = %d %s", code, body)
	}
	var rr struct {
		Candidates []struct {
			Source string `json:"source"`
		} `json:"candidates"`
		Blocks []map[string]any `json:"blocks"`
	}
	if err := json.Unmarshal(body, &rr); err != nil {
		t.Fatal(err)
	}
	if len(rr.Candidates) == 0 {
		t.Fatalf("recall returned no candidates: %s", body)
	}
	if len(rr.Blocks) == 0 {
		t.Fatalf("recall returned no blocks: %s", body)
	}
	typ, _ := rr.Blocks[0]["type"].(string)
	if typ != "files" && typ != "choices" {
		t.Fatalf("block type = %q (want files|choices)", typ)
	}
	// Missing q is an honest 400.
	code, _ = doReq(t, "GET", ts.URL+"/api/v1/recall", tok, nil)
	if code != 400 {
		t.Fatalf("recall without q = %d (want 400)", code)
	}
	// onboarding_v1 is allow-listed; an unknown key is still rejected by name.
	if !settingsAllowlist["onboarding_v1"] {
		t.Fatal("onboarding_v1 not allow-listed")
	}
	code, body = doReq(t, "POST", ts.URL+"/api/v1/settings", tok,
		jsonBody(map[string]any{"onboarding_v1": `{"done":true}`}))
	if code != 200 {
		t.Fatalf("onboarding_v1 write = %d %s", code, body)
	}
	code, body = doReq(t, "GET", ts.URL+"/api/v1/onboarding/status", tok, nil)
	if code != 200 || !strings.Contains(string(body), "\"onboarding_done\":true") {
		t.Fatalf("status after done = %d %s", code, body)
	}
}
