// Embedding pipeline endpoints: tag stats, model-swap re-embed, ANN stats.
package api

import (
	"context"
	"net/http"
	"time"

	"cognos/internal/infer"
)

// embeddingsStatus reports per-tag chunk counts + ANN health +
// endpoint detection (v3.7). ?refresh=1 forces a fresh probe.
func (s *Server) embeddingsStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	tags, _ := s.DB.EmbeddingTagStats()
	ann := s.DB.ANNStats()
	det := s.embedDetection(r.URL.Query().Get("refresh") == "1")
	writeJSON(w, 200, map[string]any{
		"tags": tags,
		"ann":  ann,
		// Active model: first embedding provider's model, else hash fallback.
		"active_tag": s.activeEmbeddingTag(),
		"detection":  det,
	})
}

func (s *Server) activeEmbeddingTag() string {
	providers := s.Router.ProvidersFor(infer.RoleEmbedding)
	if len(providers) == 0 {
		return fallbackModelTag
	}
	p := providers[0]
	model := ""
	if len(p.Models) > 0 {
		model = p.Models[0]
	}
	if model == "" {
		return p.Name
	}
	return model
}

// embeddingsReembed re-embeds every chunk not tagged with the active model
// (run after swapping embedding models; also backfills hash-fallback chunks).
func (s *Server) embeddingsReembed(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	providers := s.Router.ProvidersFor(infer.RoleEmbedding)
	if len(providers) == 0 {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "no embedding provider configured (add one in Vault → Providers)"})
		return
	}
	p := providers[0]
	tag := s.activeEmbeddingTag()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	rows, err := s.DB.ChunksWithTagOtherThan(tag, 5000)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	done, failed := 0, 0
	for _, c := range rows {
		embs, err := infer.Embed(ctx, p, "", []string{c.Text})
		if err != nil || len(embs) == 0 {
			failed++
			continue
		}
		if err := s.DB.SetChunkEmbeddingTagged(c.ID, embs[0], tag); err != nil {
			failed++
			continue
		}
		done++
	}
	// ANN was updated incrementally per chunk; rebuild anyway so centroids
	// reflect the new model's geometry (cheap at phone scale, async-safe).
	go func() {
		if _, err := s.DB.RebuildANN(); err != nil {
			// logged by caller-visible stats drift; ANN stats endpoint shows it
			_ = err
		}
	}()
	s.audit("embeddings_reembed", map[string]any{"tag": tag, "done": done, "failed": failed})
	writeJSON(w, 200, map[string]any{"ok": true, "tag": tag, "reembedded": done, "failed": failed})
}

// embeddingsANNRebuild forces an ANN retrain (after bulk model swaps).
func (s *Server) embeddingsANNRebuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	st, err := s.DB.RebuildANN()
	if err != nil {
		writeErr(w, 500, "ann_rebuild_failed", err.Error())
		return
	}
	writeJSON(w, 200, st)
}
