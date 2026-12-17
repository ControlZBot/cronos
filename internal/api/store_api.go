// Store / onboarding / backup handlers (v2 unified-app layer).
// The cognos binary is the ONE download; models, runtime, corpora and
// cloud presets are fetched from inside the app via internal/download.
package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cognos/internal/agent"
	"cognos/internal/download"
	"cognos/internal/infer"
	"cognos/internal/ingest"
	"cognos/internal/store"
)

// ---------- store catalog ----------

type catalogItemView struct {
	download.Item
	Installed     bool   `json:"installed"`
	InstalledSize int64  `json:"installed_size,omitempty"`
	ActiveJobID   string `json:"active_job_id,omitempty"`
	// v4 hardware tiers (labelled CPU estimates; see /api/v1/hardware).
	ModelTier string `json:"model_tier,omitempty"` // scout|main|heavy (models only)
	EstTokS   string `json:"est_tok_s_cpu,omitempty"`
	// v4.1 measured tok/s for this exact model on this device (absent
	// until real runs exist — see MeasuredTokS).
	MeasuredTokS *store.MeasuredModel `json:"measured_tok_s,omitempty"`
	// Release pass: RAM-need estimate (~0.6 GB/1B Q4 + headroom).
	EstRAMMB int64 `json:"est_ram_mb,omitempty"`
}

func (s *Server) storeCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	installed := map[string]download.InstalledModel{}
	for _, im := range s.DL.InstalledModels() {
		installed[im.ID] = im
		installed[im.Filename] = im
	}
	active := map[string]string{}
	for _, j := range s.DL.Jobs() {
		switch j.Status {
		case download.StatusQueued, download.StatusDownloading, download.StatusVerifying, download.StatusInstalling:
			active[j.ItemID] = j.ID
		}
	}
	runtimeInstalled := s.DL.RuntimePath() != ""
	if s.RuntimePathOverride != "" {
		runtimeInstalled = true
	}
	// v4.1: measured tok/s per model id (exact catalog/model-id match).
	measuredByModel := map[string]*store.MeasuredModel{}
	if measured, err := s.DB.MeasuredTokS(500); err == nil {
		for i := range measured {
			cp := measured[i]
			measuredByModel[cp.Model] = &cp
		}
	}
	out := make([]catalogItemView, 0, 16)
	for _, it := range download.Catalog() {
		v := catalogItemView{Item: it}
		switch it.Kind {
		case "model":
			if im, ok := installed[it.ID]; ok {
				v.Installed = true
				v.InstalledSize = im.Size
			}
			tier, tokS, _ := tierForParams(it.Params)
			v.ModelTier = tier
			v.EstTokS = tokS
			v.EstRAMMB = estRAMMBForParams(it.Params)
			if mm, ok := measuredByModel[it.ID]; ok {
				v.MeasuredTokS = mm
			} else if mm, ok := measuredByModel[it.Filename]; ok {
				v.MeasuredTokS = mm
			}
		case "runtime":
			if it.ID == "runtime-qnn-genie" {
				// Installed only when the exec probe passed at install
				// (marker file); extracted-but-unprobed stays uninstalled.
				if _, err := os.Stat(filepath.Join(s.Cfg.DataDir, "runtime", "qnn", ".cognos-qnn-probed")); err == nil {
					v.Installed = true
				}
			} else {
				v.Installed = runtimeInstalled
			}
		case "corpus":
			p := filepath.Join(s.DL.CorporaDir(), it.Filename)
			if st, err := os.Stat(p); err == nil {
				v.Installed = true
				v.InstalledSize = st.Size()
			}
		}
		if jid, ok := active[it.ID]; ok {
			v.ActiveJobID = jid
		}
		out = append(out, v)
	}
	writeJSON(w, 200, map[string]any{
		"items":            out,
		"runtime_path":     s.effectiveRuntimePath(),
		"has_runtime":      runtimeInstalled,
		"default_model":    download.DefaultModelID,
		"models_dir":       s.DL.ModelsDir(),
		"installed_models": s.DL.InstalledModels(),
	})
}

func (s *Server) effectiveRuntimePath() string {
	if s.RuntimePathOverride != "" {
		return s.RuntimePathOverride
	}
	if p := s.DL.RuntimePath(); p != "" {
		return p
	}
	if p, err := lookPathErr("llama-server"); err == nil {
		return p
	}
	return ""
}

// ---------- downloads ----------

func (s *Server) storeDownloads(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"jobs": s.DL.Jobs()})
	case http.MethodPost:
		var body struct {
			ItemID    string `json:"item_id"`
			SourceURL string `json:"source_url,omitempty"` // v4.1 user override (QNN/runtime)
			SHA256    string `json:"sha256,omitempty"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		item := download.ByID(body.ItemID)
		if item == nil {
			writeErr(w, 404, "unknown_item", fmt.Sprintf("no catalog item %q", body.ItemID))
			return
		}
		if item.Kind == "provider_preset" {
			writeErr(w, 400, "not_downloadable", "provider presets are added via POST /api/v1/store/presets/{id}")
			return
		}
		// Disk-space precheck (honest: servers lie about sizes sometimes,
		// so this is a floor check, and the transfer itself reports errors).
		if item.SizeBytes > 0 {
			if _, free, err := download.StatFSFree(s.Cfg.DataDir); err == nil && free < item.SizeBytes*11/10 {
				writeErr(w, 507, "insufficient_space", fmt.Sprintf("need ~%d bytes for %s, only %d free", item.SizeBytes, item.ID, free))
				return
			}
		}
		var j download.Job
		var err error
		if body.SourceURL != "" || body.ItemID == "runtime-qnn-genie" {
			j, err = s.DL.StartWithSource(body.ItemID, body.SourceURL, body.SHA256)
		} else {
			j, err = s.DL.Start(body.ItemID)
		}
		if err != nil {
			writeErr(w, 400, "start_failed", err.Error())
			return
		}
		writeJSON(w, 202, j)
	default:
		writeErr(w, 405, "method_not_allowed", "GET/POST only")
	}
}

func (s *Server) storeDownloadItem(w http.ResponseWriter, r *http.Request) {
	// /api/v1/store/downloads/{id}[/cancel|/resume]
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/store/downloads/")
	parts := strings.Split(rest, "/")
	id := parts[0]
	if id == "" {
		writeErr(w, 404, "not_found", "missing download id")
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}
	switch action {
	case "cancel":
		if r.Method != http.MethodPost {
			writeErr(w, 405, "method_not_allowed", "POST only")
			return
		}
		if !s.DL.Cancel(id) {
			writeErr(w, 404, "not_found", "download not found or already finished")
			return
		}
		writeJSON(w, 200, map[string]any{"id": id, "status": "cancelling"})
	case "resume":
		if r.Method != http.MethodPost {
			writeErr(w, 405, "method_not_allowed", "POST only")
			return
		}
		j, err := s.DL.Resume(id)
		if err != nil {
			writeErr(w, 400, "resume_failed", err.Error())
			return
		}
		writeJSON(w, 202, j)
	default:
		j, ok := s.DL.Job(id)
		if !ok {
			writeErr(w, 404, "not_found", "download not found")
			return
		}
		writeJSON(w, 200, j)
	}
}

func (s *Server) storeItemDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, 405, "method_not_allowed", "DELETE only")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/store/items/")
	if id == "" {
		writeErr(w, 400, "bad_id", "missing item id")
		return
	}
	// Refuse to delete the currently loaded model file out from under the server.
	if cur, ok := s.DB.GetSetting("local_model_id"); ok && strings.Trim(cur, "\"") == id {
		writeErr(w, 409, "model_loaded", "unload this model first (POST /api/v1/store/models/unload)")
		return
	}
	if err := s.DL.DeleteInstalled(id); err != nil {
		writeErr(w, 404, "not_installed", err.Error())
		return
	}
	s.broadcast(agent.Event{Kind: "store_item_removed", Status: "done", At: time.Now().UTC()})
	writeJSON(w, 200, map[string]any{"id": id, "deleted": true})
}

// ---------- local model lifecycle ----------

func (s *Server) modelLoad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/store/models/")
	id = strings.TrimSuffix(id, "/load")
	id = strings.TrimSuffix(id, "/")
	if id == "" || strings.Contains(id, "/") {
		writeErr(w, 400, "bad_id", "missing model id")
		return
	}
	var path string
	for _, im := range s.DL.InstalledModels() {
		if im.ID == id || im.Filename == id {
			path = im.Path
			id = im.ID
			break
		}
	}
	if path == "" {
		writeErr(w, 404, "not_installed", fmt.Sprintf("model %q is not downloaded — download it first", id))
		return
	}
	bin := s.effectiveRuntimePath()
	if bin == "" {
		writeErr(w, 409, "no_runtime", "llama.cpp runtime not installed — install it from the Store (or put llama-server on PATH)")
		return
	}
	pid, err := s.spawnLocalServer(bin, path)
	if err != nil {
		writeErr(w, 500, "spawn_failed", err.Error())
		return
	}
	_ = s.DB.SetSetting("local_model_id", jsonString(id))
	_ = s.DB.SetSetting("local_model_path", jsonString(path))
	_ = s.DB.SetSetting("local_runtime_path", jsonString(bin))
	port := s.localServerPort
	_ = s.DB.SetSetting("local_server_port", fmt.Sprintf("%d", port))
	s.broadcast(agent.Event{Kind: "model_loaded", Status: "done", At: time.Now().UTC()})
	writeJSON(w, 200, map[string]any{
		"model_id": id, "path": path, "runtime": bin, "pid": pid, "port": port,
		"base_url": s.localBaseURL(), "note": "local provider registered (roles: chat, heavy)",
	})
}

func (s *Server) modelUnload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	s.stopLocalServer()
	_ = s.DB.DeleteSetting("local_model_id")
	_ = s.DB.DeleteSetting("local_model_path")
	writeJSON(w, 200, map[string]any{"unloaded": true})
}

// spawnLocalServer starts the managed llama-server under the supervisor,
// waits for /v1/models, and registers/updates the managed local provider.
// Returns the supervisor process id.
func (s *Server) spawnLocalServer(bin, modelPath string) (int64, error) {
	s.stopLocalServer() // replace any previously loaded model
	port := s.localServerPort
	args := []string{"-m", modelPath, "--host", "127.0.0.1", "--port", fmt.Sprintf("%d", port), "-c", "8192", "--threads", "4"}
	pid, err := s.startProcess("llama-server", bin, args, "never")
	if err != nil {
		return 0, fmt.Errorf("spawn llama-server: %w", err)
	}
	s.localMu.Lock()
	s.localProcID = pid
	s.localMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	base := s.localBaseURL()
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			return pid, fmt.Errorf("llama-server did not come up within 90s (last error: %v; see logs/llama-server.log)", lastErr)
		default:
		}
		probeCtx, pcancel := context.WithTimeout(ctx, 4*time.Second)
		models, err := infer.ProbeModels(probeCtx, store.Provider{BaseURL: base})
		pcancel()
		if err == nil && len(models) > 0 {
			break
		}
		lastErr = err
		time.Sleep(800 * time.Millisecond)
	}
	// Register/update the managed local provider (keyless, loopback).
	provs, _ := s.DB.ListProviders()
	var existingID int64
	for _, p := range provs {
		if p.Name == "Local (managed)" {
			existingID = p.ID
			break
		}
	}
	modelName := filepath.Base(modelPath)
	_, err = s.DB.UpsertProvider(store.Provider{
		ID: existingID, Name: "Local (managed)", Kind: "local", BaseURL: base,
		Models: []string{modelName}, Roles: []string{"chat", "heavy"},
		Enabled: true, Priority: 10, ContextTokens: 8192,
	})
	if err != nil {
		return pid, fmt.Errorf("llama-server up (pid %d) but provider registration failed: %w", pid, err)
	}
	return pid, nil
}

func (s *Server) stopLocalServer() {
	s.localMu.Lock()
	pid := s.localProcID
	s.localProcID = 0
	s.localMu.Unlock()
	if pid > 0 {
		_ = s.stopProcess(pid)
	}
}

func (s *Server) localBaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/v1", s.localServerPort)
}

// ensureLocalAutostart respawns the previously loaded model, if any.
// Called from main on boot (best-effort, logged, never fatal).
func (s *Server) EnsureLocalAutostart() {
	modelPath, ok1 := s.DB.GetSetting("local_model_path")
	modelID, ok2 := s.DB.GetSetting("local_model_id")
	if !ok1 || !ok2 || modelPath == "" {
		return
	}
	modelPath = strings.Trim(modelPath, "\"")
	if _, err := os.Stat(modelPath); err != nil {
		fmt.Printf("autostart: model file gone (%s) — skipping\n", modelPath)
		return
	}
	if p, ok := s.DB.GetSetting("local_server_port"); ok {
		var port int
		if _, err := fmt.Sscanf(strings.Trim(p, "\""), "%d", &port); err == nil && port > 0 {
			s.localServerPort = port
		}
	}
	bin := s.effectiveRuntimePath()
	if bin == "" {
		fmt.Println("autostart: no llama-server runtime found — skipping local model")
		return
	}
	pid, err := s.spawnLocalServer(bin, modelPath)
	if err != nil {
		fmt.Printf("autostart: %v\n", err)
		return
	}
	fmt.Printf("autostart: local model %s up (supervisor pid %d, %s)\n", modelID, pid, s.localBaseURL())
}

// ---------- provider presets ----------

func (s *Server) storePresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/store/presets/")
	id := strings.TrimSuffix(rest, "/")
	it := download.ByID(id)
	if it == nil || it.Kind != "provider_preset" {
		writeErr(w, 404, "unknown_preset", fmt.Sprintf("no preset %q", id))
		return
	}
	var body struct {
		APIKey string `json:"api_key"`
	}
	_ = decodeJSON(r, &body)
	if it.NeedsAPIKey && strings.TrimSpace(body.APIKey) == "" {
		writeErr(w, 400, "api_key_required", fmt.Sprintf("%s needs an API key", it.Name))
		return
	}
	saved, err := s.DB.UpsertProvider(store.Provider{
		Name: it.ProviderName, Kind: it.ProviderKind, BaseURL: it.BaseURL, APIKey: strings.TrimSpace(body.APIKey),
		Models: it.DefaultModels, Roles: it.Roles, Enabled: true, Priority: 50, ContextTokens: 128000,
	})
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	// Probe immediately so the UI can show reachability honestly.
	probeOK := false
	probeNote := ""
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	if _, err := infer.ProbeModels(ctx, *saved); err == nil {
		probeOK = true
	} else {
		probeNote = err.Error()
	}
	cancel()
	writeJSON(w, 201, map[string]any{
		"provider": providerView(*saved), "probe_ok": probeOK, "probe_note": probeNote,
	})
}

// ---------- onboarding ----------

func (s *Server) onboardingStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	rep := download.DetectEnv(s.Cfg.DataDir)
	provs, _ := s.DB.ListProviders()
	rep.Providers = len(provs)
	models := s.DL.InstalledModels()
	loadedID, _ := s.DB.GetSetting("local_model_id")
	hasDefault := false
	for _, im := range models {
		if im.ID == download.DefaultModelID {
			hasDefault = true
		}
	}
	ready := rep.HasRuntime && len(models) > 0 && len(provs) > 0
	writeJSON(w, 200, map[string]any{
		"env":               rep,
		"installed_models":  models,
		"has_default_model": hasDefault,
		"default_model_id":  download.DefaultModelID,
		"loaded_model_id":   strings.Trim(loadedID, "\""),
		"ready":             ready,
		"next_steps":        onboardingNextSteps(rep, len(models), len(provs)),
	})
}

func onboardingNextSteps(rep download.EnvReport, models, providers int) []string {
	var steps []string
	if !rep.HasRuntime {
		steps = append(steps, "install_runtime: llama.cpp server is not present")
	}
	if models == 0 {
		steps = append(steps, "download_model: no local model yet (default: "+download.DefaultModelID+")")
	}
	if providers == 0 {
		steps = append(steps, "add_provider: add a cloud preset or load a local model")
	}
	if len(steps) == 0 {
		steps = append(steps, "ready: chat, search, agent and the PTY are live")
	}
	return steps
}

type installAllResponse struct {
	RuntimeJob  string   `json:"runtime_job_id,omitempty"`
	ModelJob    string   `json:"model_job_id,omitempty"`
	Errors      []string `json:"errors,omitempty"`
	Probability string   `json:"mode,omitempty"`
}

func (s *Server) onboardingInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	resp := installAllResponse{Probability: "async"}
	// Runtime (skip when already present).
	if s.effectiveRuntimePath() == "" {
		j, err := s.DL.Start("runtime-llamacpp")
		if err != nil {
			resp.Errors = append(resp.Errors, "runtime: "+err.Error())
		} else {
			resp.RuntimeJob = j.ID
		}
	}
	// Default phone model (skip when installed).
	haveDefault := false
	for _, im := range s.DL.InstalledModels() {
		if im.ID == download.DefaultModelID {
			haveDefault = true
		}
	}
	if !haveDefault {
		j, err := s.DL.Start(download.DefaultModelID)
		if err != nil {
			resp.Errors = append(resp.Errors, "model: "+err.Error())
		} else {
			resp.ModelJob = j.ID
		}
	}
	status := 202
	if resp.RuntimeJob == "" && resp.ModelJob == "" && len(resp.Errors) > 0 {
		status = 500
	}
	writeJSON(w, status, resp)
}

// ---------- backup / restore ----------

type backupManifest struct {
	App              string            `json:"app"`
	Format           int               `json:"format"`
	CreatedAt        string            `json:"created_at"`
	Counts           map[string]int64  `json:"counts"`
	Settings         map[string]string `json:"settings"`
	Note             string            `json:"note"`
	ModelsIncluded   bool              `json:"models_included"`
	ModelsNote       string            `json:"models_note,omitempty"`
	WorkspaceSkipped bool              `json:"workspace_skipped,omitempty"`
}

func (s *Server) backupDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	// Encrypted variant: ?encrypted=1&passphrase=… (min 8 chars). The whole
	// zip is built in memory, encrypted, and streamed as one blob — the
	// passphrase is never stored or logged.
	if r.URL.Query().Get("encrypted") == "1" {
		pass := r.URL.Query().Get("passphrase")
		if len(pass) < 8 {
			writeErr(w, 400, "weak_passphrase", "passphrase must be at least 8 characters")
			return
		}
		var buf bytes.Buffer
		if err := s.writeBackupZip(&buf); err != nil {
			writeErr(w, 500, "backup_failed", err.Error())
			return
		}
		enc, err := encryptBackupBytes(pass, buf.Bytes())
		if err != nil {
			writeErr(w, 500, "backup_failed", err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="cognos-backup.enc"`)
		_, _ = w.Write(enc)
		s.audit("backup_encrypted_export", map[string]any{"bytes": len(enc)})
		return
	}
	// VACUUM INTO a consistent snapshot (safe under WAL).
	snapPath := filepath.Join(s.Cfg.DataDir, "backup-snapshot.db")
	_ = os.Remove(snapPath)
	if _, err := s.DB.SQL().Exec(`VACUUM INTO ?`, snapPath); err != nil {
		writeErr(w, 500, "backup_failed", "snapshot: "+err.Error())
		return
	}
	defer os.Remove(snapPath)

	counts := map[string]int64{}
	for _, tbl := range []string{"sessions", "episodes", "chunks", "entities", "relations", "documents", "providers"} {
		var n int64
		_ = s.DB.SQL().QueryRow("SELECT COUNT(*) FROM " + tbl).Scan(&n)
		counts[tbl] = n
	}
	settings, _ := s.DB.AllSettings()
	attFiles, wsFiles, wsSkipped := s.backupFileCounts()
	counts["attachments"] = attFiles
	counts["workspace_files"] = wsFiles
	manifest := backupManifest{
		App: "cronos", Format: 2, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Counts: counts, Settings: settings, WorkspaceSkipped: wsSkipped,
		ModelsIncluded: false,
		ModelsNote:     "Model weights are NOT included (re-download them after restore) — everything else is: vault DB, attachments, Linux workspace files.",
		Note:           "cronos.db is a VACUUM snapshot of the vault. Restore via POST /api/v1/backup/import. Provider API keys are inside the DB — treat this file as secret. Connector credentials are encrypted with the .cronos-vault-key file (NOT in this backup) — reconnect connectors after restoring on a new device.",
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="cronos-backup.zip"`)
	zw := zip.NewWriter(w)
	defer zw.Close()
	if err := s.writeBackupEntries(zw, snapPath, mb); err != nil {
		return // headers already sent; nothing useful left to do
	}
}

// writeBackupZip builds the full backup zip in memory (encrypted path).
func (s *Server) writeBackupZip(dst *bytes.Buffer) error {
	snapPath := filepath.Join(s.Cfg.DataDir, "backup-snapshot.db")
	_ = os.Remove(snapPath)
	if _, err := s.DB.SQL().Exec(`VACUUM INTO ?`, snapPath); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	defer os.Remove(snapPath)
	_, _, wsSkipped := s.backupFileCounts()
	manifest := backupManifest{
		App: "cronos", Format: 2, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		WorkspaceSkipped: wsSkipped, ModelsIncluded: false,
		ModelsNote: "Model weights are NOT included (re-download them after restore).",
		Note:       "encrypted Cronos backup (AES-256-GCM, PBKDF2-HMAC-SHA256 210k iters). Connector credentials need the .cronos-vault-key file to decrypt — reconnect after restoring on a new device.",
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	zw := zip.NewWriter(dst)
	if err := s.writeBackupEntries(zw, snapPath, mb); err != nil {
		return err
	}
	return zw.Close()
}

func (s *Server) writeBackupEntries(zw *zip.Writer, snapPath string, manifestJSON []byte) error {
	mw, err := zw.Create("manifest.json")
	if err != nil {
		return err
	}
	if _, err := mw.Write(manifestJSON); err != nil {
		return err
	}
	df, err := os.Open(snapPath)
	if err != nil {
		return err
	}
	defer df.Close()
	dw, err := zw.Create("cronos.db")
	if err != nil {
		return err
	}
	if _, err := io.Copy(dw, df); err != nil {
		return err
	}
	if tb, err := os.ReadFile(s.Cfg.TokenPath()); err == nil {
		tw, _ := zw.Create("token")
		_, _ = tw.Write(tb)
	}
	// v2: attachment files (bytes referenced by the DB rows).
	attDir := filepath.Join(s.Cfg.DataDir, "attachments")
	if entries, err := os.ReadDir(attDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if err := addFileToZip(zw, "attachments/"+e.Name(), filepath.Join(attDir, e.Name())); err != nil {
				return err
			}
		}
	}
	// v2: Linux workspace subtree (<data>/workspace) — user/agent files.
	wsDir := filepath.Join(s.Cfg.DataDir, "workspace")
	_, _, wsSkipped := s.backupFileCounts()
	if !wsSkipped {
		var total int64
		_ = filepath.WalkDir(wsDir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, rerr := filepath.Rel(wsDir, p)
			if rerr != nil || strings.HasPrefix(rel, "..") {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			total += info.Size()
			if total > (1 << 30) {
				return filepath.SkipAll
			}
			return addFileToZip(zw, "workspace/"+filepath.ToSlash(rel), p)
		})
	}
	return nil
}

const backupWorkspaceCap = 1 << 30

func addFileToZip(zw *zip.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

// backupFileCounts: (attachment files, workspace files, workspaceSkipped).
func (s *Server) backupFileCounts() (int64, int64, bool) {
	var att int64
	if entries, err := os.ReadDir(filepath.Join(s.Cfg.DataDir, "attachments")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				att++
			}
		}
	}
	var ws int64
	var wsBytes int64
	_ = filepath.WalkDir(filepath.Join(s.Cfg.DataDir, "workspace"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ws++
		if info, ierr := d.Info(); ierr == nil {
			wsBytes += info.Size()
		}
		return nil
	})
	return att, ws, wsBytes > backupWorkspaceCap
}

func (s *Server) backupImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20) // 512 MB cap, honest 413 beyond
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "bad_upload", "expected multipart/form-data with field 'file'")
		return
	}
	var zipBytes []byte
	var passphrase string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, 400, "bad_upload", err.Error())
			return
		}
		if part.FormName() == "file" {
			zipBytes, err = io.ReadAll(part)
			if err != nil {
				writeErr(w, 400, "bad_upload", err.Error())
				return
			}
		}
		if part.FormName() == "passphrase" {
			b, _ := io.ReadAll(part)
			passphrase = strings.TrimSpace(string(b))
		}
	}
	// Encrypted envelope unwrap (auto-detected; passphrase required).
	if isEncryptedBackup(zipBytes) {
		if passphrase == "" {
			writeErr(w, 400, "passphrase_required", "this backup is encrypted — include the passphrase form field")
			return
		}
		pt, err := decryptBackupBytes(passphrase, zipBytes)
		if err != nil {
			writeErr(w, 400, "decrypt_failed", err.Error())
			return
		}
		zipBytes = pt
	}
	if len(zipBytes) == 0 {
		writeErr(w, 400, "bad_upload", "no file part")
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		writeErr(w, 400, "bad_zip", err.Error())
		return
	}
	var dbEntry *zip.File
	var manifestOK bool
	for _, f := range zr.File {
		switch f.Name {
		case "cronos.db", "cognos.db": // legacy entry accepted during migration
			dbEntry = f
		case "manifest.json":
			manifestOK = true
		}
	}
	if dbEntry == nil {
		writeErr(w, 400, "bad_zip", "backup has no cronos.db")
		return
	}
	// Stage + validate (must open as SQLite with our tables) before replacing.
	staged := filepath.Join(s.Cfg.DataDir, "restore-staged.db")
	_ = os.Remove(staged)
	rc, err := dbEntry.Open()
	if err != nil {
		writeErr(w, 400, "bad_zip", err.Error())
		return
	}
	sf, err := os.Create(staged)
	if err != nil {
		rc.Close()
		writeErr(w, 500, "restore_failed", err.Error())
		return
	}
	if _, err := io.Copy(sf, rc); err != nil {
		sf.Close()
		rc.Close()
		writeErr(w, 500, "restore_failed", err.Error())
		return
	}
	sf.Close()
	rc.Close()
	// Validate by opening read-only and probing the schema version table.
	if !validateStagedDB(staged) {
		_ = os.Remove(staged)
		writeErr(w, 400, "bad_db", "staged cronos.db fails schema validation (not a Cronos backup?)")
		return
	}
	// Swap: current DB is quarantined, staged becomes live. The daemon must
	// be restarted for the new DB handle? No — SQLite reopen is handled by
	// closing + the process exiting is cleaner. We do the honest thing:
	// replace files, tell the client a restart is required, and exit-code
	// the process via a delayed os.Exit is too magical — instead return a
	// clear "restart_required" so wrappers/systemd/proot supervisors relaunch.
	quarantine := filepath.Join(s.Cfg.DataDir, "cronos.db.pre-restore-"+time.Now().Format("150405"))
	_ = s.DB.SQL().Close()
	for _, suf := range []string{"", "-wal", "-shm"} {
		_ = os.Rename(s.Cfg.DBPath+suf, quarantine+suf)
	}
	if err := os.Rename(staged, s.Cfg.DBPath); err != nil {
		writeErr(w, 500, "restore_failed", "swap: "+err.Error())
		return
	}
	// v2: extract attachment/workspace files with zip-slip guards
	// (entries whose cleaned path escapes the target root are skipped
	// and counted — never written outside).
	var attN, wsN, skipped int64
	for _, f := range zr.File {
		var root, prefix string
		switch {
		case strings.HasPrefix(f.Name, "attachments/"):
			root, prefix = filepath.Join(s.Cfg.DataDir, "attachments"), "attachments/"
		case strings.HasPrefix(f.Name, "workspace/"):
			root, prefix = filepath.Join(s.Cfg.DataDir, "workspace"), "workspace/"
		default:
			continue
		}
		rel := strings.TrimPrefix(f.Name, prefix)
		escapes := false
		for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
			if seg == ".." {
				escapes = true
			}
		}
		clean := filepath.Clean("/" + filepath.ToSlash(rel))
		dest := filepath.Join(root, clean)
		if rel == "" || escapes || !strings.HasPrefix(dest, root) {
			skipped++
			continue
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			skipped++
			continue
		}
		rc, err := f.Open()
		if err != nil {
			skipped++
			continue
		}
		out, err := os.Create(dest)
		if err != nil {
			rc.Close()
			skipped++
			continue
		}
		_, _ = io.Copy(out, rc)
		out.Close()
		rc.Close()
		if strings.HasPrefix(f.Name, "attachments/") {
			attN++
		} else {
			wsN++
		}
	}
	writeJSON(w, 200, map[string]any{
		"restored": true, "manifest_present": manifestOK,
		"attachments_restored": attN, "workspace_files_restored": wsN,
		"entries_skipped":  skipped,
		"restart_required": true,
		"note":             "vault files replaced (previous DB kept as cronos.db.pre-restore-*). Restart Cronos to load the restored vault.",
	})
}

// corpusIngestHook ingests a downloaded corpus text into the vault.
// (Wired as the download manager's completion callback in NewServer via
// installCorpusHook; kept here beside the handlers that use it.)
func (s *Server) ingestDownloadedCorpus(path, title string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return ingest.IngestTextWithEmbedder(s.DB, title, "corpus", string(b), s.embedder())
}
