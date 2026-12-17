package store

import (
	"fmt"
	"strings"
)

// ---------- episode reactions (final UI pass tapbacks) ----------

var validReactions = map[string]bool{
	"heart": true, "thumb_up": true, "thumb_down": true,
	"ha": true, "emphasis": true, "question": true,
}

func ValidReaction(r string) bool { return validReactions[r] }

func (d *DB) SetReaction(episodeID int64, reaction string) error {
	reaction = strings.TrimSpace(reaction)
	if reaction != "" && !ValidReaction(reaction) {
		return fmt.Errorf("invalid reaction %q", reaction)
	}
	if _, err := d.sql.Exec(`DELETE FROM episode_reactions WHERE episode_id=?`, episodeID); err != nil {
		return err
	}
	if reaction == "" {
		return nil
	}
	_, err := d.sql.Exec(`INSERT INTO episode_reactions(episode_id,reaction,created_at) VALUES(?,?,?)`,
		episodeID, reaction, ts(d.now()))
	return err
}

func (d *DB) ListReactions(sessionID int64) (map[int64]string, error) {
	out := map[int64]string{}
	rows, err := d.sql.Query(`SELECT r.episode_id,r.reaction FROM episode_reactions r JOIN episodes e ON e.id=r.episode_id WHERE e.session_id=?`, sessionID)
	if err != nil {
		return out, nil
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var r string
		if err := rows.Scan(&id, &r); err == nil {
			out[id] = r
		}
	}
	return out, nil
}

// ---------- documents (RAG knowledge panel) ----------

type DocumentInfo struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	SourceType string `json:"source_type"`
	SourceURI  string `json:"source_uri"`
	ChunkCount int    `json:"chunk_count"`
	CreatedAt  string `json:"created_at"`
}

func (d *DB) ListDocuments() ([]DocumentInfo, error) {
	rows, err := d.sql.Query(`SELECT d.id,d.title,d.source_type,d.source_uri,d.created_at,(SELECT COUNT(*) FROM chunks c WHERE c.document_id=d.id) FROM documents d ORDER BY d.id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DocumentInfo{}
	for rows.Next() {
		var di DocumentInfo
		if err := rows.Scan(&di.ID, &di.Title, &di.SourceType, &di.SourceURI, &di.CreatedAt, &di.ChunkCount); err != nil {
			return nil, err
		}
		out = append(out, di)
	}
	return out, rows.Err()
}

// DeleteDocument removes a document and its chunks (FTS triggers maintain
// the index). Episode-linked chunks (document_id=0) are untouched.
func (d *DB) DeleteDocument(id int64) (int, bool, error) {
	var title string
	err := d.sql.QueryRow(`SELECT title FROM documents WHERE id=?`, id).Scan(&title)
	if err != nil {
		return 0, false, nil
	}
	n, err := d.sql.Exec(`DELETE FROM chunks WHERE document_id=?`, id)
	if err != nil {
		return 0, true, err
	}
	cnt, _ := n.RowsAffected()
	if _, err := d.sql.Exec(`DELETE FROM documents WHERE id=?`, id); err != nil {
		return int(cnt), true, err
	}
	return int(cnt), true, nil
}
