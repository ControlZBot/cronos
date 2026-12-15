package api

import (
	"net/http"
	"strconv"
	"time"

	"cognos/internal/store"
)

// searchDebug returns retrieval diagnostics: ANN health, embedding tags,
// and the fused hit list for a query (ranks visible). Cheap; token-gated.
func (s *Server) searchDebug(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	q := r.URL.Query().Get("q")
	limit := 10
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	start := time.Now()
	// v3.9: real embedder when configured; hash fallback labelled honestly.
	mode := "hash_fallback"
	var qv []float32
	if embFn := s.embedder(); embFn != nil {
		if emb, err := embFn(q); err == nil && len(emb) > 0 {
			qv, mode = emb, "real"
		}
	}
	if qv == nil {
		qv = store.HashEmbedding(q)
	}
	activeTag := s.activeEmbeddingTag()
	hits, err := s.DB.HybridSearch(q, store.SearchParams{Limit: limit, QueryVec: qv, ActiveTag: activeTag})
	if err != nil {
		writeErr(w, 500, "search_error", err.Error())
		return
	}
	tags, _ := s.DB.EmbeddingTagStats()
	warning := ""
	if activeTag != "" {
		other := 0
		for t, n := range tags {
			if t != activeTag {
				other += n
			}
		}
		if other > 0 {
			warning = "vector search restricted to active_tag; chunks with other tags contribute BM25 only — re-embed to unify"
		}
	}
	avgs, _ := s.DB.TraceSectionAverages(200)
	writeJSON(w, 200, map[string]any{
		"query":         q,
		"hits":          hits,
		"ann":           s.DB.ANNStats(),
		"tags":          tags,
		"active_tag":    activeTag,
		"embedder_mode": mode,
		"warning":       warning,
		"trace_avg":     avgs,
		"latency_ms":    time.Since(start).Milliseconds(),
	})
}
