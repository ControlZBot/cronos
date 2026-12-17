package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// PendingDecision is a parked questionnaire/gate awaiting the user
// (Cronos Stage 5). Safe independent work may continue; the dependent
// step stays parked until answered, dismissed (skip/neutral), or
// cancelled. Decisions persist across restarts and recents dismissal.
type PendingDecision struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"` // questionnaire|approval|escalation|recall|permission
	Scope       string `json:"scope,omitempty"`
	Title       string `json:"title,omitempty"`
	PayloadJSON string `json:"payload_json"`
	Status      string `json:"status"` // pending|answered|skipped|cancelled
	AnswerJSON  string `json:"answer_json,omitempty"`
	SessionID   int64  `json:"session_id,omitempty"`
	EpisodeID   int64  `json:"episode_id,omitempty"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func (d *DB) ensureDecisionsSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS pending_decisions(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 kind TEXT NOT NULL DEFAULT 'questionnaire',
 scope TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL DEFAULT '',
 payload_json TEXT NOT NULL DEFAULT '{}',
 status TEXT NOT NULL DEFAULT 'pending',
 answer_json TEXT NOT NULL DEFAULT '',
 session_id INTEGER NOT NULL DEFAULT 0,
 episode_id INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_decisions_status ON pending_decisions(status, id DESC);`)
	return err
}

// CreatePendingDecision parks a new decision and returns its id.
func (d *DB) CreatePendingDecision(kind, scope, title, payloadJSON string, sessionID, episodeID int64) (int64, error) {
	if kind == "" {
		kind = "questionnaire"
	}
	if payloadJSON == "" {
		payloadJSON = "{}"
	}
	now := ts(d.now())
	r, err := d.sql.Exec(`INSERT INTO pending_decisions(kind,scope,title,payload_json,status,answer_json,session_id,episode_id,created_at,updated_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?)`, kind, scope, title, payloadJSON, "pending", "", sessionID, episodeID, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	return id, nil
}

// AnswerPendingDecision records the user's answer (or skip) and unparks
// the dependent step. Answer JSON is stored verbatim for audit.
func (d *DB) AnswerPendingDecision(id int64, status, answerJSON string) error {
	if status != "answered" && status != "skipped" && status != "cancelled" {
		return fmt.Errorf("invalid decision status %q", status)
	}
	res, err := d.sql.Exec(`UPDATE pending_decisions SET status=?, answer_json=?, updated_at=? WHERE id=? AND status='pending'`,
		status, answerJSON, ts(d.now()), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("decision #%d not found or already resolved", id)
	}
	return nil
}

// ListPendingDecisions returns pending (or all, when status="") decisions.
func (d *DB) ListPendingDecisions(status string, limit int) ([]PendingDecision, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id,kind,scope,title,payload_json,status,answer_json,session_id,episode_id,created_at,updated_at FROM pending_decisions`
	args := []any{}
	if strings.TrimSpace(status) != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingDecision
	for rows.Next() {
		var p PendingDecision
		if err := rows.Scan(&p.ID, &p.Kind, &p.Scope, &p.Title, &p.PayloadJSON, &p.Status, &p.AnswerJSON, &p.SessionID, &p.EpisodeID, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPendingDecision reads one decision by id.
func (d *DB) GetPendingDecision(id int64) (PendingDecision, bool, error) {
	var p PendingDecision
	err := d.sql.QueryRow(`SELECT id,kind,scope,title,payload_json,status,answer_json,session_id,episode_id,created_at,updated_at FROM pending_decisions WHERE id=?`, id).Scan(
		&p.ID, &p.Kind, &p.Scope, &p.Title, &p.PayloadJSON, &p.Status, &p.AnswerJSON, &p.SessionID, &p.EpisodeID, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return PendingDecision{}, false, nil
	}
	if err != nil {
		return PendingDecision{}, false, err
	}
	return p, true, nil
}

func decisionPayloadJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var _ = time.Now
