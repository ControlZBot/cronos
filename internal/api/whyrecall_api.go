package api

import (
	"encoding/json"
	"strings"
	"time"
)

// Why-recall (v3.7): extract only fields the stored context_trace
// actually recorded (rag_hits/cross_chat_hits with bm25/dense ranks +
// score, recall_mode). Missing data ⇒ nil (field omitted), never invented.

type traceHit struct {
	ChunkID   int64   `json:"chunk_id"`
	Score     float64 `json:"score"`
	BM25Rank  int     `json:"bm25_rank,omitempty"`
	DenseRank int     `json:"dense_rank,omitempty"`
	Preview   string  `json:"preview,omitempty"`
}

type recallTrace struct {
	RecallMode    string     `json:"recall_mode,omitempty"`
	RAGHits       []traceHit `json:"rag_hits,omitempty"`
	CrossChatHits []traceHit `json:"cross_chat_hits,omitempty"`
}

// parseTraceRecall parses an episode's stored trace JSON. Returns nil
// when there is no recall data worth showing.
func parseTraceRecall(traceJSON string) map[string]any {
	if strings.TrimSpace(traceJSON) == "" || traceJSON == "{}" {
		return nil
	}
	var tr recallTrace
	if json.Unmarshal([]byte(traceJSON), &tr) != nil {
		return nil
	}
	if len(tr.RAGHits) == 0 && len(tr.CrossChatHits) == 0 {
		return nil
	}
	out := map[string]any{}
	if tr.RecallMode != "" {
		out["mode"] = tr.RecallMode
	}
	if len(tr.RAGHits) > 0 {
		out["rag_hits"] = tr.RAGHits
	}
	if len(tr.CrossChatHits) > 0 {
		out["cross_chat_hits"] = tr.CrossChatHits
	}
	return out
}

// whyRecalledChunk finds the newest episode whose trace recalled this
// chunk and reports the recorded ranks/score for it.
func (s *Server) whyRecalledChunk(chunkID int64) map[string]any {
	rows, err := s.DB.SQL().Query(`SELECT id,created_at,context_trace_json FROM episodes
	 WHERE context_trace_json LIKE ? ORDER BY id DESC LIMIT 20`, "%rag_hits%")
	if err != nil {
		return nil
	}
	defer rows.Close()
	type epRow struct {
		id    int64
		at    string
		trace string
	}
	candidates := []epRow{}
	for rows.Next() {
		var r epRow
		if err := rows.Scan(&r.id, &r.at, &r.trace); err == nil {
			candidates = append(candidates, r)
		}
	}
	for _, c := range candidates {
		why := recallForChunk(c.trace, chunkID)
		if why == nil {
			continue
		}
		why["episode_id"] = c.id
		if t, err := time.Parse("2006-01-02T15:04:05Z", c.at); err == nil {
			why["episode_at"] = t.Format(time.RFC3339)
		}
		return why
	}
	return nil
}

func recallForChunk(traceJSON string, chunkID int64) map[string]any {
	if strings.TrimSpace(traceJSON) == "" {
		return nil
	}
	var tr recallTrace
	if json.Unmarshal([]byte(traceJSON), &tr) != nil {
		return nil
	}
	find := func(hits []traceHit, source string) map[string]any {
		for _, h := range hits {
			if h.ChunkID == chunkID {
				out := map[string]any{"source": source, "score": h.Score}
				if h.BM25Rank > 0 {
					out["bm25_rank"] = h.BM25Rank
				}
				if h.DenseRank > 0 {
					out["dense_rank"] = h.DenseRank
				}
				if tr.RecallMode != "" {
					out["mode"] = tr.RecallMode
				}
				return out
			}
		}
		return nil
	}
	if out := find(tr.RAGHits, "rag"); out != nil {
		return out
	}
	if out := find(tr.CrossChatHits, "cross_chat"); out != nil {
		return out
	}
	return nil
}
