// v3.1 conversation-memory endpoints: backfill historical episodes into the
// searchable vault, and report coverage so the UI can show progress.
package api

import (
	"net/http"
	"strconv"
)

// memoryBackfill POST /api/v1/memory/backfill — index historical episodes.
func (s *Server) memoryBackfill(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	limit := 500
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	done, err := s.Mem.BackfillEpisodes(limit)
	if err != nil {
		writeErr(w, 500, "backfill_error", err.Error())
		return
	}
	total, chunked, _ := s.DB.EpisodeBackfillStats()
	writeJSON(w, 200, map[string]any{
		"indexed_this_pass": done,
		"episodes_total":    total,
		"episodes_chunked":  chunked,
		"remaining":         total - chunked,
	})
}

// memoryBackfillStatus GET /api/v1/memory/backfill/status
func (s *Server) memoryBackfillStatus(w http.ResponseWriter, r *http.Request) {
	total, chunked, err := s.DB.EpisodeBackfillStats()
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"episodes_total":   total,
		"episodes_chunked": chunked,
		"remaining":        total - chunked,
		"coverage_pct":     pctOf(chunked, total),
		"mode":             "cross-chat conversation memory (episodes chunked into vault)",
		"auto_on_boot":     true,
		"graph_embeddings": true,
		"recall":           "Pack: graph triples (keyword+vector) + cross-chat episode recall + document RAG",
	})
}

func pctOf(part, total int64) float64 {
	if total == 0 {
		return 100
	}
	return float64(part) * 100 / float64(total)
}
