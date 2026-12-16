package store

import (
	"database/sql"
	"time"
)

// ---------- proactive memory nudges (v3.7) ----------
//
// Deterministic, deduped suggestions: "this new notification mentions
// Ali, who has an open task …". Stored with entity+topic dedupe key,
// day window, expiry, and dismiss state. No previews in diagnostics.

func (d *DB) ensureNudgeSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS memory_nudges(
 id INTEGER PRIMARY KEY AUTOINCREMENT, entity_key TEXT NOT NULL, topic_key TEXT NOT NULL,
 dedupe_key TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '', band TEXT NOT NULL DEFAULT 'soon',
 trigger_kind TEXT NOT NULL DEFAULT '', trigger_id INTEGER NOT NULL DEFAULT 0,
 fact_id INTEGER NOT NULL DEFAULT 0, task_id INTEGER NOT NULL DEFAULT 0,
 dismissed INTEGER NOT NULL DEFAULT 0, opened INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL, expires_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_nudge_dedupe ON memory_nudges(dedupe_key);
CREATE INDEX IF NOT EXISTS idx_nudge_created ON memory_nudges(created_at);`)
	mig := func(col, decl string) error {
		var name string
		err := d.sql.QueryRow(`SELECT name FROM pragma_table_info('memory_nudges') WHERE name=?`, col).Scan(&name)
		if err == sql.ErrNoRows {
			_, e := d.sql.Exec(`ALTER TABLE memory_nudges ADD COLUMN ` + col + ` ` + decl)
			return e
		}
		return nil // err==nil: column exists; other errors ignored (best-effort)
	}
	for _, c := range []struct{ col, decl string }{
		{"match_kind", "TEXT NOT NULL DEFAULT ''"},
		{"confidence", "INTEGER NOT NULL DEFAULT 0"},
		{"verdict", "TEXT NOT NULL DEFAULT ''"},
		{"deliver_after", "TEXT NOT NULL DEFAULT ''"},
	} {
		if e := mig(c.col, c.decl); e != nil {
			return e
		}
	}
	return err
}

// MemoryNudge is one proactive suggestion row (owner API only).
type MemoryNudge struct {
	ID          int64  `json:"id"`
	EntityKey   string `json:"entity_key"`
	TopicKey    string `json:"topic_key"`
	DedupeKey   string `json:"dedupe_key"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Reason      string `json:"reason"`
	Band        string `json:"band"`
	TriggerKind string `json:"trigger_kind"`
	TriggerID   int64  `json:"trigger_id"`
	FactID      int64  `json:"fact_id"`
	TaskID      int64  `json:"task_id"`
	Dismissed   bool   `json:"dismissed"`
	Opened      bool   `json:"opened"`
	// v3.8: deterministic confidence + match evidence + outcome.
	MatchKind    string    `json:"match_kind"`
	Confidence   int       `json:"confidence"`
	Verdict      string    `json:"verdict,omitempty"`
	DeliverAfter time.Time `json:"deliver_after,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// AddMemoryNudge inserts a nudge unless the dedupe key already has one
// today (or a dismissed one within the dedupe window). Returns
// (id, created). Existing live row ⇒ (0,false).
func (d *DB) AddMemoryNudge(n MemoryNudge) (int64, bool, error) {
	now := d.now()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now
	}
	if n.ExpiresAt.IsZero() {
		n.ExpiresAt = n.CreatedAt.Add(48 * time.Hour)
	}
	dayStart := time.Date(n.CreatedAt.Year(), n.CreatedAt.Month(), n.CreatedAt.Day(), 0, 0, 0, 0, n.CreatedAt.Location())
	// Dedupe: any nudge with this key created today (local day) blocks.
	var count int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM memory_nudges WHERE dedupe_key=? AND created_at>=?`,
		n.DedupeKey, ts(dayStart)).Scan(&count)
	if err == nil && count > 0 {
		return 0, false, nil
	}
	// Dismissed suppression: a dismissed nudge with this key blocks for 7 days.
	err = d.sql.QueryRow(`SELECT COUNT(*) FROM memory_nudges WHERE dedupe_key=? AND dismissed=1 AND created_at>=?`,
		n.DedupeKey, ts(now.Add(-7*24*time.Hour))).Scan(&count)
	if err == nil && count > 0 {
		return 0, false, nil
	}
	deliverAfter := ""
	if !n.DeliverAfter.IsZero() {
		deliverAfter = n.DeliverAfter.UTC().Format(time.RFC3339)
	}
	r, err := d.sql.Exec(`INSERT INTO memory_nudges(entity_key,topic_key,dedupe_key,title,body,reason,band,
	 trigger_kind,trigger_id,fact_id,task_id,dismissed,opened,match_kind,confidence,verdict,deliver_after,created_at,expires_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		n.EntityKey, n.TopicKey, n.DedupeKey, n.Title, n.Body, n.Reason, n.Band,
		n.TriggerKind, n.TriggerID, n.FactID, n.TaskID, boolInt(n.Dismissed), boolInt(n.Opened),
		n.MatchKind, n.Confidence, n.Verdict, deliverAfter,
		ts(n.CreatedAt), ts(n.ExpiresAt))
	if err != nil {
		return 0, false, err
	}
	id, _ := r.LastInsertId()
	return id, true, nil
}

// ListMemoryNudges returns live (unexpired) nudges newest first.
func (d *DB) ListMemoryNudges(limit int, includeDismissed bool) ([]MemoryNudge, error) {
	if limit <= 0 {
		limit = 20
	}
	q := `SELECT id,entity_key,topic_key,dedupe_key,title,body,reason,band,trigger_kind,trigger_id,
	 fact_id,task_id,dismissed,opened,match_kind,confidence,verdict,deliver_after,created_at,expires_at FROM memory_nudges WHERE expires_at>=?`
	if !includeDismissed {
		q += ` AND dismissed=0`
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := d.sql.Query(q, ts(d.now()), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNudges(rows)
}

// DismissMemoryNudge marks one nudge dismissed.
func (d *DB) DismissMemoryNudge(id int64) error {
	_, err := d.sql.Exec(`UPDATE memory_nudges SET dismissed=1 WHERE id=?`, id)
	return err
}

// OpenMemoryNudge marks one nudge opened.
func (d *DB) OpenMemoryNudge(id int64) error {
	_, err := d.sql.Exec(`UPDATE memory_nudges SET opened=1 WHERE id=?`, id)
	return err
}

// NudgeExistsForKeyToday reports whether a nudge with this dedupe key
// was created on the given day (used by tests/dedupe checks).
func (d *DB) NudgeExistsForKeyToday(key string, day time.Time) bool {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM memory_nudges WHERE dedupe_key=? AND created_at>=? AND created_at<?`,
		key, ts(start), ts(start.Add(24*time.Hour))).Scan(&n)
	return err == nil && n > 0
}

func scanNudges(rows *sql.Rows) ([]MemoryNudge, error) {
	out := []MemoryNudge{}
	for rows.Next() {
		var n MemoryNudge
		var dis, opn, conf int
		var created, expires, deliverAfter string
		if err := rows.Scan(&n.ID, &n.EntityKey, &n.TopicKey, &n.DedupeKey, &n.Title, &n.Body, &n.Reason, &n.Band,
			&n.TriggerKind, &n.TriggerID, &n.FactID, &n.TaskID, &dis, &opn,
			&n.MatchKind, &conf, &n.Verdict, &deliverAfter, &created, &expires); err != nil {
			return nil, err
		}
		n.Dismissed = dis != 0
		n.Opened = opn != 0
		n.Confidence = conf
		if deliverAfter != "" {
			if t, err := time.Parse(time.RFC3339, deliverAfter); err == nil {
				n.DeliverAfter = t
			} else {
				n.DeliverAfter = ParseTS(deliverAfter)
			}
		}
		n.CreatedAt = ParseTS(created)
		n.ExpiresAt = ParseTS(expires)
		out = append(out, n)
	}
	return out, rows.Err()
}
