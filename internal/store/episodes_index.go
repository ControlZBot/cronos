// Conversation indexing: episodes chunked into the searchable vault so raw
// conversation text is retrievable cross-chat (not just extracted facts).
package store

import (
	"database/sql"
	"strings"
	"time"
)

// ChunkEpisodeText splits one episode's text into ~targetTokens chunks,
// sentence-aware, with overlap. Pure function (no DB) for testability.
func ChunkEpisodeText(text string, targetTokens int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if targetTokens <= 0 {
		targetTokens = 400
	}
	targetRunes := targetTokens * 4 // ~4 chars/token heuristic
	if len([]rune(text)) <= targetRunes {
		return []string{text}
	}
	// Sentence split on ". ", "! ", "? ", newline.
	var sentences []string
	start := 0
	runes := []rune(text)
	for i := 0; i < len(runes)-1; i++ {
		c := runes[i]
		if (c == '.' || c == '!' || c == '?' || c == '\n') && runes[i+1] == ' ' {
			sentences = append(sentences, string(runes[start:i+1]))
			start = i + 1
		}
	}
	if start < len(runes) {
		sentences = append(sentences, string(runes[start:]))
	}
	if len(sentences) == 0 {
		sentences = []string{text}
	}
	var chunks []string
	var cur strings.Builder
	overlap := 40 // runes of trailing overlap
	for _, s := range sentences {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if len([]rune(cur.String()))+len([]rune(s))+1 > targetRunes && cur.Len() > 0 {
			chunks = append(chunks, cur.String())
			tail := cur.String()
			tr := []rune(tail)
			if len(tr) > overlap {
				tail = string(tr[len(tr)-overlap:])
			}
			cur.Reset()
			cur.WriteString(tail)
			cur.WriteString(" ")
		}
		cur.WriteString(s)
		cur.WriteString(" ")
	}
	if cur.Len() > 0 {
		chunks = append(chunks, strings.TrimSpace(cur.String()))
	}
	if len(chunks) == 0 {
		return []string{text}
	}
	return chunks
}

// EpisodeChunked reports whether an episode already has chunks.
func (d *DB) EpisodeChunked(episodeID int64) (bool, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM chunks WHERE episode_id=?`, episodeID).Scan(&n)
	return n > 0, err
}

// IndexEpisodeChunks chunks + embeds + stores one episode (idempotent:
// skips when chunks already exist). embed nil ⇒ hash-fallback embedding.
func (d *DB) IndexEpisodeChunks(ep Episode, embed func(string) (Embedding, error)) (int, error) {
	text := strings.TrimSpace(ep.Content)
	if text == "" {
		return 0, nil
	}
	// Short/system/tool noise isn't worth indexing; user+assistant turns are.
	if ep.Role != "user" && ep.Role != "assistant" {
		return 0, nil
	}
	exists, err := d.EpisodeChunked(ep.ID)
	if err != nil {
		return 0, err
	}
	if exists {
		return 0, nil
	}
	chunks := ChunkEpisodeText(text, 400)
	now := time.Now().UTC().Format(time.RFC3339)
	for i, ch := range chunks {
		var emb Embedding
		if embed != nil {
			emb, _ = embed(ch)
		}
		if emb == nil {
			emb = HashEmbedding(ch)
		}
		if _, err := d.sql.Exec(`INSERT INTO chunks(document_id,episode_id,chunk_index,text,token_est,embedding,embedding_dim,embedding_tag,created_at)
		 VALUES(NULL,?,?,?, ?,?,?,?,?)`, ep.ID, i, ch, len(ch)/4, EncodeEmbedding(emb), len(emb), fallbackTag(emb), now); err != nil {
			return i, err
		}
		// ANN is fed by EncodeEmbedding side channel: find the new id.
		var id int64
		if err := d.sql.QueryRow(`SELECT last_insert_rowid()`).Scan(&id); err == nil && id > 0 {
			d.ANN().Add(id, emb)
		}
	}
	return len(chunks), nil
}

func fallbackTag(emb Embedding) string {
	if len(emb) == 384 {
		return "hash384-v1"
	}
	return ""
}

// EpisodeBackfillStats reports indexing coverage (episodes vs chunked).
func (d *DB) EpisodeBackfillStats() (total, chunked int64, err error) {
	err = d.sql.QueryRow(`SELECT COUNT(*) FROM episodes WHERE role IN ('user','assistant') AND content != ''`).Scan(&total)
	if err != nil {
		return 0, 0, err
	}
	err = d.sql.QueryRow(`SELECT COUNT(DISTINCT episode_id) FROM chunks WHERE episode_id IS NOT NULL`).Scan(&chunked)
	return total, chunked, err
}

// UnindexedEpisodes lists user/assistant episodes lacking chunks (oldest first).
func (d *DB) UnindexedEpisodes(limit int) ([]Episode, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := d.sql.Query(`SELECT e.id,e.session_id,e.role,e.content FROM episodes e
	 WHERE e.role IN ('user','assistant') AND e.content != ''
	 AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.episode_id=e.id)
	 ORDER BY e.id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Episode
	for rows.Next() {
		var e Episode
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Role, &e.Content); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EpisodeProvenance resolves session + timestamp for a chunk hit's episode.
func (d *DB) EpisodeProvenance(episodeID int64) (sessionID int64, createdAt string, ok bool) {
	var s sql.NullInt64
	var t sql.NullString
	err := d.sql.QueryRow(`SELECT session_id, created_at FROM episodes WHERE id=?`, episodeID).Scan(&s, &t)
	if err != nil {
		return 0, "", false
	}
	return s.Int64, t.String, s.Valid
}
