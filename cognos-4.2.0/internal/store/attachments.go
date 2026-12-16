// Attachments + episode lineage (Tier 2): files attached to chat turns,
// extracted text, and parent/branch pointers for regenerate/branch flows.
package store

import (
	"encoding/json"
	"fmt"
)

// Attachment is one uploaded file bound to a session/episode.
type Attachment struct {
	ID            int64  `json:"id"`
	EpisodeID     int64  `json:"episode_id,omitempty"`
	SessionID     int64  `json:"session_id"`
	Filename      string `json:"filename"`
	MediaType     string `json:"media_type"`
	Kind          string `json:"kind"` // image | audio | text | file
	SizeBytes     int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	Path          string `json:"path"`
	ExtractedText string `json:"extracted_text,omitempty"`
	CreatedAt     string `json:"created_at"`
}

// AddAttachment persists attachment metadata (file bytes live under
// <data>/attachments/).
func (d *DB) AddAttachment(a *Attachment) (int64, error) {
	if a.CreatedAt == "" {
		a.CreatedAt = ts(d.now())
	}
	var ep any
	if a.EpisodeID > 0 {
		ep = a.EpisodeID
	}
	r, err := d.sql.Exec(`INSERT INTO attachments(episode_id,session_id,filename,media_type,kind,size_bytes,sha256,path,extracted_text,created_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?)`, ep, a.SessionID, a.Filename, a.MediaType, a.Kind, a.SizeBytes, a.SHA256, a.Path, a.ExtractedText, a.CreatedAt)
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	a.ID = id
	return id, nil
}

// GetAttachment loads one attachment.
func (d *DB) GetAttachment(id int64) (*Attachment, error) {
	var a Attachment
	var epNull *int64
	err := d.sql.QueryRow(`SELECT id, episode_id, session_id, filename, media_type, kind, size_bytes, sha256, path, extracted_text, created_at
	 FROM attachments WHERE id=?`, id).Scan(&a.ID, &epNull, &a.SessionID, &a.Filename, &a.MediaType, &a.Kind, &a.SizeBytes, &a.SHA256, &a.Path, &a.ExtractedText, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	if epNull != nil {
		a.EpisodeID = *epNull
	}
	return &a, nil
}

// ListAttachments returns attachments for a session (or episode when >0).
func (d *DB) ListAttachments(sessionID, episodeID int64) ([]Attachment, error) {
	q := `SELECT id, episode_id, session_id, filename, media_type, kind, size_bytes, sha256, path, extracted_text, created_at FROM attachments`
	var args []any
	switch {
	case episodeID > 0:
		q += ` WHERE episode_id=?`
		args = append(args, episodeID)
	case sessionID > 0:
		q += ` WHERE session_id=?`
		args = append(args, sessionID)
	}
	q += ` ORDER BY id`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		var epNull *int64
		if err := rows.Scan(&a.ID, &epNull, &a.SessionID, &a.Filename, &a.MediaType, &a.Kind, &a.SizeBytes, &a.SHA256, &a.Path, &a.ExtractedText, &a.CreatedAt); err != nil {
			return nil, err
		}
		if epNull != nil {
			a.EpisodeID = *epNull
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetEpisodeBlocks records structured answer blocks JSON on the episode.
func (d *DB) SetEpisodeBlocks(episodeID int64, blocksJSON string) error {
	if blocksJSON == "" {
		blocksJSON = "[]"
	}
	_, err := d.sql.Exec(`UPDATE episodes SET blocks_json=? WHERE id=?`, blocksJSON, episodeID)
	return err
}

// SetEpisodeAttachments records the attachment IDs JSON on the episode row.
func (d *DB) SetEpisodeAttachments(episodeID int64, ids []int64) error {
	b, _ := json.Marshal(ids)
	_, err := d.sql.Exec(`UPDATE episodes SET attachments_json=? WHERE id=?`, string(b), episodeID)
	return err
}

// EpisodeChain walks parent pointers from episodeID to the root
// (oldest first). Distinct from EpisodeLineage (v3.go), which returns the
// (parentID, sensitive) pair for one row.
func (d *DB) EpisodeChain(episodeID int64) ([]Episode, error) {
	var chain []Episode
	cur := episodeID
	seen := map[int64]bool{}
	for cur > 0 && !seen[cur] {
		seen[cur] = true
		var e Episode
		var parent *int64
		err := d.sql.QueryRow(`SELECT id,session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at,parent_episode_id,COALESCE(attachments_json,'[]'),COALESCE(blocks_json,'[]')
		 FROM episodes WHERE id=?`, cur).Scan(&e.ID, &e.SessionID, &e.Role, &e.Content, &e.Provider, &e.Model, &e.LatencyMs, &e.TokensIn, &e.TokensOut, &e.ToolCallsJSON, &e.ContextTraceJSON, &e.TagsJSON, &e.CreatedAt, &parent, &e.AttachmentsJSON, &e.BlocksJSON)
		if err != nil {
			break
		}
		if parent != nil {
			e.ParentID = *parent
		}
		chain = append(chain, e)
		if parent == nil {
			break
		}
		cur = *parent
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain, nil
}

// EpisodeBranches lists episodes whose parent is parentID (regenerations).
func (d *DB) EpisodeBranches(parentID int64) ([]Episode, error) {
	rows, err := d.sql.Query(`SELECT id,session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at,parent_episode_id,COALESCE(attachments_json,'[]'),COALESCE(blocks_json,'[]')
	 FROM episodes WHERE parent_episode_id=? ORDER BY id`, parentID)
	if err != nil {
		return nil, fmt.Errorf("branches: %w", err)
	}
	defer rows.Close()
	var out []Episode
	for rows.Next() {
		var e Episode
		var parent *int64
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Role, &e.Content, &e.Provider, &e.Model, &e.LatencyMs, &e.TokensIn, &e.TokensOut, &e.ToolCallsJSON, &e.ContextTraceJSON, &e.TagsJSON, &e.CreatedAt, &parent, &e.AttachmentsJSON, &e.BlocksJSON); err != nil {
			return nil, err
		}
		if parent != nil {
			e.ParentID = *parent
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
