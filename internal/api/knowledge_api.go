// Knowledge expansion endpoints: watched folders, RSS feeds, cartridge
// builder. Watch configs persist in settings; the sweep runs on demand and
// via the automation engine (interval rules can call watch_sweep).
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cognos/internal/automation"
	"cognos/internal/ingest"
)

// ---------- watched folders ----------

const (
	watchSettingKey = "watch_folders"
	watchStatePfx   = "watch_state_"
)

func (s *Server) loadWatches() []ingest.WatchConfig {
	var out []ingest.WatchConfig
	if v, ok := s.DB.GetSetting(watchSettingKey); ok {
		_ = json.Unmarshal([]byte(strings.Trim(v, `" `)), &out)
	}
	return out
}

func (s *Server) saveWatches(ws []ingest.WatchConfig) error {
	b, _ := json.Marshal(ws)
	return s.DB.SetSetting(watchSettingKey, string(b))
}

func (s *Server) watches(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		writeJSON(w, 200, s.loadWatches())
	case "POST":
		var body ingest.WatchConfig
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		if body.Path == "" {
			writeErr(w, 400, "missing_path", "path required")
			return
		}
		ws := s.loadWatches()
		found := false
		for i := range ws {
			if ws[i].Path == body.Path {
				ws[i] = body
				found = true
			}
		}
		if !found {
			ws = append(ws, body)
		}
		if err := s.saveWatches(ws); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		// Immediate first sweep so the user sees results now.
		n, _ := s.sweepWatch(body.Path)
		writeJSON(w, 201, map[string]any{"watch": body, "ingested_now": n})
	case "DELETE":
		path := r.URL.Query().Get("path")
		var keep []ingest.WatchConfig
		for _, wc := range s.loadWatches() {
			if wc.Path != path {
				keep = append(keep, wc)
			}
		}
		_ = s.saveWatches(keep)
		writeJSON(w, 200, map[string]any{"removed": path})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// sweepWatch ingests changed files in one folder, updating persisted state.
func (s *Server) sweepWatch(dir string) (int, error) {
	var prev map[string]string
	if v, ok := s.DB.GetSetting(watchStatePfx + dir); ok {
		_ = json.Unmarshal([]byte(strings.Trim(v, `" `)), &prev)
	}
	if prev == nil {
		prev = map[string]string{}
	}
	changed, next, err := ingest.ScanFolder(dir, prev)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range changed {
		b, err := os.ReadFile(p)
		if err != nil || len(b) > 5<<20 {
			continue
		}
		if _, err := ingest.IngestTextWithEmbedder(s.DB, filepath.Base(p), "watch:"+dir, string(b), s.embedder()); err == nil {
			n++
		}
	}
	b, _ := json.Marshal(next)
	_ = s.DB.SetSetting(watchStatePfx+dir, string(b))
	if n > 0 {
		s.fireAutoEvent(automation.Event{Kind: "watch_ingested", Detail: map[string]any{"dir": dir, "files": n}})
	}
	return n, nil
}

// sweepAllWatches runs every enabled watch (automation action target).
func (s *Server) sweepAllWatches(ctx context.Context) (int, error) {
	total := 0
	for _, wc := range s.loadWatches() {
		if !wc.Enabled {
			continue
		}
		n, err := s.sweepWatch(wc.Path)
		if err == nil {
			total += n
		}
	}
	return total, nil
}

// ---------- RSS ----------

func (s *Server) ingestRSS(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if body.URL == "" || (!strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://")) {
		writeErr(w, 400, "bad_url", "http(s) feed URL required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	n, title, err := ingest.IngestFeedURL(ctx, s.DB, body.URL, s.embedder())
	if err != nil {
		writeErr(w, 400, "rss_error", err.Error())
		return
	}
	s.fireAutoEvent(automation.Event{Kind: "ingest_done", Detail: map[string]any{"feed": title, "items": n}})
	writeJSON(w, 201, map[string]any{"items_ingested": n, "feed_title": title})
}

// ---------- cartridge builder ----------

func (s *Server) buildCartridge(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		Title  string  `json:"title"`
		DocIDs []int64 `json:"doc_ids,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	name := body.Title
	if name == "" {
		name = "cart-" + time.Now().Format("150405")
	}
	outPath := filepath.Join(s.Cfg.DataDir, "cartridges", sanitizeName(name)+".cogcar")
	n, title, err := s.DB.BuildCartridge(outPath, name, body.DocIDs)
	if err != nil {
		writeErr(w, 500, "build_failed", err.Error())
		return
	}
	cart, err := s.DB.UpsertCartridge(outPath, title, n, "ok")
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("cartridge_built", map[string]any{"path": outPath, "chunks": n})
	writeJSON(w, 201, map[string]any{"cartridge": cart, "chunks": n, "path": outPath})
}
