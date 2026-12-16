package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- Cronos Stage 8: destructive-work snapshots ----------
//
// Before destructive local changes (delete/overwrite/bulk move, DB
// restore, memory prune), Cronos snapshots the affected paths into
// <dataDir>/snapshots/<id>/ with a manifest (paths, sizes, sha256,
// created_at, reason). Restore copies files back (originals that differ
// today are first re-snapshotted as a safety snapshot). Snapshots are
// kept until the user deletes them; storage total is always reported
// honestly with the API.

const (
	snapshotDirName   = "snapshots"
	snapshotMaxBytes  = 512 << 20 // 512 MiB per snapshot guardrail
	snapshotWarnBytes = 2 << 30   // warn (not block) above 2 GiB total
)

type SnapshotEntry struct {
	Path   string `json:"path"` // vault-relative
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	IsDir  bool   `json:"is_dir,omitempty"`
}

type SnapshotManifest struct {
	ID         string          `json:"id"`
	CreatedAt  string          `json:"created_at"`
	Reason     string          `json:"reason"`
	Tool       string          `json:"tool,omitempty"`
	Entries    []SnapshotEntry `json:"entries"`
	TotalBytes int64           `json:"total_bytes"`
}

func snapshotRoot(dataDir string) string { return filepath.Join(dataDir, snapshotDirName) }

// snapshotForTool creates a snapshot for a destructive tool call. Paths
// are extracted from common arg keys; memory/DB destructive tools get a
// vault DB vacuum snapshot instead. Returns a label for the result text.
func (s *Server) snapshotForTool(ctx context.Context, tool string, args map[string]any) (string, error) {
	switch tool {
	case "memory_forget", "memory_forget_subject", "memory_prune", "session_delete", "episode_delete":
		// Vault-level destructive ops: one DB snapshot covers them all.
		m, err := s.createDBSnapshot("pre-" + tool)
		if err != nil {
			return "", err
		}
		return m.ID, nil
	}
	paths := extractSnapshotPaths(args)
	if len(paths) == 0 {
		// Nothing file-backed to snapshot (e.g. graph fact edits are
		// supersede-audited by design). Proceed without a label.
		return "", nil
	}
	m, err := s.createFileSnapshot(paths, "pre-"+tool, tool)
	if err != nil {
		return "", err
	}
	return m.ID, nil
}

func extractSnapshotPaths(args map[string]any) []string {
	var out []string
	for _, k := range []string{"path", "file", "target", "destination", "dest", "src", "source"} {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	for _, k := range []string{"paths", "files"} {
		if arr, ok := args[k].([]any); ok {
			for _, v := range arr {
				if str, ok := v.(string); ok && strings.TrimSpace(str) != "" {
					out = append(out, str)
				}
			}
		}
	}
	return out
}

func (s *Server) createFileSnapshot(paths []string, reason, tool string) (SnapshotManifest, error) {
	id := time.Now().UTC().Format("20060102-150405") + "-" + shortRand(4)
	dir := filepath.Join(snapshotRoot(s.Cfg.DataDir), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return SnapshotManifest{}, err
	}
	m := SnapshotManifest{ID: id, CreatedAt: time.Now().UTC().Format(time.RFC3339), Reason: reason, Tool: tool}
	var total int64
	for _, p := range paths {
		rel := filepath.Clean("/" + p)
		if rel == "/" || rel == "." {
			continue
		}
		full, err := filepathLocalToData(s.Cfg.DataDir, rel)
		if err != nil {
			continue // jail escape attempt: never snapshot outside vault
		}
		info, err := os.Stat(full)
		if err != nil {
			continue // creating (not overwriting) — nothing to preserve
		}
		dest := filepath.Join(dir, rel)
		if info.IsDir() {
			n, herr := copyTree(full, dest)
			total += n
			m.Entries = append(m.Entries, SnapshotEntry{Path: rel, Size: n, IsDir: true})
			if herr != nil {
				return m, herr
			}
			continue
		}
		if info.Size() > snapshotMaxBytes {
			return m, fmt.Errorf("snapshot guardrail: %s exceeds %d bytes cap", p, snapshotMaxBytes)
		}
		sum, err := copyFileHash(full, dest)
		if err != nil {
			return m, err
		}
		total += info.Size()
		m.Entries = append(m.Entries, SnapshotEntry{Path: rel, Size: info.Size(), SHA256: sum})
	}
	m.TotalBytes = total
	if total > snapshotMaxBytes {
		_ = os.RemoveAll(dir)
		return m, fmt.Errorf("snapshot guardrail: total %d exceeds cap", total)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600); err != nil {
		return m, err
	}
	if len(m.Entries) == 0 {
		_ = os.RemoveAll(dir)
		return SnapshotManifest{ID: "", Reason: reason}, nil
	}
	return m, nil
}

func (s *Server) createDBSnapshot(reason string) (SnapshotManifest, error) {
	id := time.Now().UTC().Format("20060102-150405") + "-" + shortRand(4)
	dir := filepath.Join(snapshotRoot(s.Cfg.DataDir), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return SnapshotManifest{}, err
	}
	dest := filepath.Join(dir, "cronos.db")
	if _, err := s.DB.SQL().Exec(`VACUUM INTO ?`, dest); err != nil {
		_ = os.RemoveAll(dir)
		return SnapshotManifest{}, fmt.Errorf("db snapshot: %w", err)
	}
	fi, _ := os.Stat(dest)
	var sum string
	if fi != nil {
		sum, _ = hashFile(dest)
	}
	m := SnapshotManifest{
		ID: id, CreatedAt: time.Now().UTC().Format(time.RFC3339), Reason: reason,
		Entries: []SnapshotEntry{{Path: "cronos.db", Size: fiSize(fi), SHA256: sum}},
	}
	if fi != nil {
		m.TotalBytes = fi.Size()
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600); err != nil {
		return m, err
	}
	return m, nil
}

// restoreSnapshot copies a snapshot's files back into the vault. Current
// versions of differing paths are safety-snapshotted first.
func (s *Server) restoreSnapshot(id string) (string, error) {
	id = filepath.Base(strings.TrimSpace(id))
	dir := filepath.Join(snapshotRoot(s.Cfg.DataDir), id)
	mb, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", fmt.Errorf("snapshot %q not found", id)
	}
	var m SnapshotManifest
	if err := json.Unmarshal(mb, &m); err != nil {
		return "", err
	}
	// Safety snapshot of current state for the same paths.
	var curPaths []string
	for _, e := range m.Entries {
		if e.Path != "cronos.db" {
			curPaths = append(curPaths, e.Path)
		}
	}
	safety := ""
	if len(curPaths) > 0 {
		if sm, serr := s.createFileSnapshot(curPaths, "pre-restore-"+id, "restore"); serr == nil && sm.ID != "" {
			safety = sm.ID
		}
	}
	for _, e := range m.Entries {
		src := filepath.Join(dir, e.Path)
		dst, err := filepathLocalToData(s.Cfg.DataDir, e.Path)
		if err != nil {
			continue
		}
		if e.IsDir {
			if err := os.RemoveAll(dst); err != nil {
				return "", err
			}
			if _, err := copyTree(src, dst); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return "", err
		}
		if _, err := copyFileHash(src, dst); err != nil {
			return "", err
		}
	}
	label := "restored " + id
	if safety != "" {
		label += " (previous state kept as " + safety + ")"
	}
	return label, nil
}

func (s *Server) listSnapshots() ([]SnapshotManifest, int64, bool) {
	root := snapshotRoot(s.Cfg.DataDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return []SnapshotManifest{}, 0, false
	}
	var out []SnapshotManifest
	var total int64
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		mb, err := os.ReadFile(filepath.Join(root, e.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		var m SnapshotManifest
		if json.Unmarshal(mb, &m) == nil {
			out = append(out, m)
			total += m.TotalBytes
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if out == nil {
		out = []SnapshotManifest{}
	}
	return out, total, total > snapshotWarnBytes
}

// filepathLocalToData resolves a vault-relative path, rejecting escapes.
func filepathLocalToData(dataDir, rel string) (string, error) {
	clean := filepath.Clean("/" + filepath.ToSlash(rel))
	full := filepath.Join(dataDir, clean)
	root := filepath.Clean(dataDir)
	if full != root && !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes data dir")
	}
	return full, nil
}

func copyFileHash(src, dst string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyTree(src, dst string) (int64, error) {
	var total int64
	return total, filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		total += info.Size()
		if total > snapshotMaxBytes {
			return fmt.Errorf("snapshot guardrail: tree exceeds cap")
		}
		_, cerr := copyFileHash(path, target)
		return cerr
	})
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fiSize(fi os.FileInfo) int64 {
	if fi == nil {
		return 0
	}
	return fi.Size()
}

func shortRand(n int) string {
	const letters = "abcdef0123456789"
	b := make([]byte, n)
	seed := uint64(time.Now().UnixNano())
	for i := 0; i < n; i++ {
		seed = seed*6364136223846793005 + 1442695040888963407
		b[i] = letters[(seed>>33)%uint64(len(letters))]
	}
	return string(b)
}

// ---------- HTTP ----------

// GET    /api/v1/snapshots            list (+ total bytes + warn flag)
// POST   /api/v1/snapshots            {paths[], reason} create file snapshot
// POST   /api/v1/snapshots/{id}/restore
// DELETE /api/v1/snapshots/{id}
func (s *Server) snapshotsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, total, warn := s.listSnapshots()
		writeJSON(w, 200, map[string]any{
			"snapshots": list, "total_bytes": total, "storage_warn": warn,
			"note": "Snapshots are kept until you delete them. Cronos creates them automatically before destructive local changes.",
		})
	case http.MethodPost:
		var body struct {
			Paths  []string `json:"paths"`
			Reason string   `json:"reason"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "invalid_request_error", err.Error())
			return
		}
		if len(body.Paths) == 0 {
			writeErr(w, 400, "missing_paths", "paths required")
			return
		}
		reason := strings.TrimSpace(body.Reason)
		if reason == "" {
			reason = "manual"
		}
		m, err := s.createFileSnapshot(body.Paths, reason, "manual")
		if err != nil {
			writeErr(w, 400, "snapshot_error", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"snapshot": m})
	case http.MethodDelete:
		id := filepath.Base(strings.TrimSpace(r.URL.Query().Get("id")))
		if id == "" || id == "." {
			writeErr(w, 400, "missing_id", "id query param required")
			return
		}
		if err := os.RemoveAll(filepath.Join(snapshotRoot(s.Cfg.DataDir), id)); err != nil {
			writeErr(w, 500, "snapshot_error", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"deleted": id})
	default:
		writeErr(w, 405, "method_not_allowed", "GET, POST, DELETE")
	}
}

func (s *Server) snapshotRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/snapshots/")
	rest = strings.TrimSuffix(rest, "/restore")
	id := filepath.Base(strings.TrimSpace(rest))
	label, err := s.restoreSnapshot(id)
	if err != nil {
		writeErr(w, 400, "restore_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"restored": true, "label": label})
}

var _ = strconv.Itoa
