package api

import (
	"net/http"
	"strconv"
	"strings"

	"cognos/internal/store"
)

// estRAMMBForParams: ~0.6 GB weights per 1B params at Q4 + ~200 MB headroom.
func estRAMMBForParams(params string) int64 {
	p := strings.ToLower(strings.TrimSpace(params))
	s := strings.TrimSuffix(p, "b")
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0
	}
	return int64(f*600 + 200)
}

// recallHitsToBlocks turns hybrid hits into a `files` block (single
// confident hit) or a `choices` block (ambiguous — user picks).
func recallHitsToBlocks(hits []store.Hit) []map[string]any {
	if len(hits) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var opts []map[string]any
	for _, h := range hits {
		key := h.Source + "|" + h.Text
		if seen[key] {
			continue
		}
		seen[key] = true
		label := h.Source
		if h.DocumentID > 0 {
			label = "document #" + itoa64Rel(h.DocumentID)
		}
		if h.EpisodeID > 0 {
			label = "conversation"
		}
		preview := h.Text
		if len(preview) > 160 {
			preview = preview[:160] + "…"
		}
		opts = append(opts, map[string]any{
			"label": label, "preview": preview, "source": h.Source,
			"document_id": h.DocumentID, "episode_id": h.EpisodeID,
			"attachment_id": h.AttachmentID,
			"action": map[string]any{"kind": "attach",
				"document_id": h.DocumentID, "episode_id": h.EpisodeID,
				"attachment_id": h.AttachmentID},
		})
		if len(opts) >= 6 {
			break
		}
	}
	if len(opts) == 1 {
		return []map[string]any{{"type": "files", "items": opts}}
	}
	// Cronos Stage 5: genuinely ambiguous recall (multiple comparable
	// sources) becomes an adaptive questionnaire; a clear runaway winner
	// keeps the lightweight choices block.
	if store.AmbiguousRecall(hits) {
		if block, err := RecallQuestionBlock(opts); err == nil {
			return []map[string]any{block}
		}
	}
	return []map[string]any{{"type": "choices", "prompt": "Which one did you mean?",
		"options": opts, "allow_custom": true}}
}

func itoa64Rel(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// attachmentRecallHits delegates to the store sweep (shared with the
// agent tool). cloud=true excludes sensitive-bound attachments.
func attachmentRecallHits(db *store.DB, q string, limit int, cloud bool) []store.Hit {
	return db.AttachmentRecallHits(q, limit, cloud)
}

// GET /api/v1/recall?q=...&limit=6 — preview surface (Knowledge
// "find a file" + tray). Cloud-sensitive hits excluded when ?cloud=1.
func (s *Server) recallFilesEndpoint(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		writeErr(w, 400, "missing_q", "q query param required")
		return
	}
	limit := 9
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 50 {
			limit = n
		}
	}
	hits, _, err := s.DB.SearchHybridWithEmbedder(q, limit, 60, s.embedder(), s.activeEmbeddingTag())
	if err != nil {
		writeErr(w, 500, "recall_error", err.Error())
		return
	}
	cloud := r.URL.Query().Get("cloud") == "1"
	if cloud {
		filtered := hits[:0]
		for _, h := range hits {
			sens := h.EpisodeID > 0 && s.DB.IsEpisodeSensitive(h.EpisodeID)
			if !sens {
				filtered = append(filtered, h)
			}
		}
		hits = filtered
	}
	// Filename sweep: attachments are matched by name tokens too (a zip's
	// bytes are not indexed — its name and the turn that carried it are).
	hits = append(attachmentRecallHits(s.DB, q, limit, cloud), hits...)
	writeJSON(w, 200, map[string]any{
		"candidates": hits, "blocks": recallHitsToBlocks(hits), "query": q,
	})
}
