package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// ---------- v3.8 nudge learning storage ----------
//
// Settings-held per-(entity,topic) feedback counts + entity snoozes,
// and suppression counters by reason. All timestamps RFC3339 strings
// (zero time = unset). No LLM anywhere near this.

const (
	nudgeFeedbackSetting    = "nudge_feedback"
	nudgeSuppressionSetting = "nudge_suppression_counts"
)

// NudgeFeedback is one (entity_key|topic_key) learning entry. Pair
// entries carry outcome counts + last-action time; entity-only entries
// (topic part empty) carry an optional snooze expiry.
type NudgeFeedback struct {
	Opened       int       `json:"opened,omitempty"`
	Dismissed    int       `json:"dismissed,omitempty"`
	NotRelevant  int       `json:"not_relevant,omitempty"`
	LastActionAt time.Time `json:"last_action_at,omitempty"`
	// SnoozeUntil: zero = no snooze; far-future (treating 100y as
	// sentinel at API layer) is the indefinite representation used
	// by the API for snooze_days=0.
	SnoozeUntil time.Time `json:"snooze_until,omitempty"`
}

// NudgeFeedbackMap decodes the whole learning map (empty on absence/error).
func (d *DB) NudgeFeedbackMap() (map[string]NudgeFeedback, error) {
	out := map[string]NudgeFeedback{}
	v, ok := d.GetSetting(nudgeFeedbackSetting)
	if !ok || strings.TrimSpace(v) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return out, nil // corrupt learning map ⇒ treat as empty, never fail the daemon
	}
	if out == nil {
		out = map[string]NudgeFeedback{}
	}
	return out, nil
}

// SaveNudgeFeedback persists the learning map.
func (d *DB) SaveNudgeFeedback(m map[string]NudgeFeedback) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return d.SetSetting(nudgeFeedbackSetting, string(b))
}

// SuppressionCounts decodes suppression counters by reason.
func (d *DB) SuppressionCounts() (map[string]int, error) {
	out := map[string]int{}
	v, ok := d.GetSetting(nudgeSuppressionSetting)
	if !ok || strings.TrimSpace(v) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return out, nil
	}
	if out == nil {
		out = map[string]int{}
	}
	return out, nil
}

// BumpSuppression increments one suppression reason counter (best-effort).
func (d *DB) BumpSuppression(reason string) {
	m, _ := d.SuppressionCounts()
	m[reason]++
	if b, err := json.Marshal(m); err == nil {
		_ = d.SetSetting(nudgeSuppressionSetting, string(b))
	}
}

// ResetNudgeLearning clears the feedback map + suppression counters.
func (d *DB) ResetNudgeLearning() error {
	if err := d.DeleteSetting(nudgeFeedbackSetting); err != nil {
		return err
	}
	return d.DeleteSetting(nudgeSuppressionSetting)
}

// ---------- v3.8 nudge queries ----------

// ListMemoryNudgesSince returns nudges created at/after since, newest
// first. includeExpired=false keeps only live rows (expires_at >= now);
// includeExpired=true returns every row in the window (for stats).
func (d *DB) ListMemoryNudgesSince(since time.Time, limit int, includeExpired bool) ([]MemoryNudge, error) {
	if limit <= 0 {
		limit = 5000
	}
	q := `SELECT id,entity_key,topic_key,dedupe_key,title,body,reason,band,trigger_kind,trigger_id,
	 fact_id,task_id,dismissed,opened,match_kind,confidence,verdict,deliver_after,created_at,expires_at
	 FROM memory_nudges WHERE created_at>=?`
	args := []any{ts(since)}
	if !includeExpired {
		q += ` AND expires_at>=? AND dismissed=0`
		args = append(args, ts(d.now()))
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNudgeRows(rows)
}

// ListMemoryNudgesBands returns live, undismissed nudges in the given
// bands created at/after since, newest first. Empty bands ⇒ error-free
// empty result.
func (d *DB) ListMemoryNudgesBands(bands []string, since time.Time, limit int) ([]MemoryNudge, error) {
	if limit <= 0 {
		limit = 20
	}
	clean := []string{}
	seen := map[string]bool{}
	for _, b := range bands {
		b = strings.TrimSpace(strings.ToLower(b))
		if b != "" && !seen[b] {
			seen[b] = true
			clean = append(clean, b)
		}
	}
	if len(clean) == 0 {
		return []MemoryNudge{}, nil
	}
	ph := make([]string, len(clean))
	args := []any{}
	for i, b := range clean {
		ph[i] = "?"
		args = append(args, b)
	}
	args = append(args, ts(since), ts(d.now()), limit)
	q := `SELECT id,entity_key,topic_key,dedupe_key,title,body,reason,band,trigger_kind,trigger_id,
	 fact_id,task_id,dismissed,opened,match_kind,confidence,verdict,deliver_after,created_at,expires_at
	 FROM memory_nudges WHERE dismissed=0 AND expires_at>=? AND created_at>=? AND band IN (` +
		strings.Join(ph, ",") + `) ORDER BY created_at DESC, id DESC LIMIT ?`
	// Arg order must match: band IN (...) comes after created/expires in
	// the SQL above; rebuild args in placeholder order.
	args = []any{}
	for _, b := range clean {
		args = append(args, b)
	}
	args = append(args, ts(since), ts(d.now()), limit)
	_ = q
	q2 := `SELECT id,entity_key,topic_key,dedupe_key,title,body,reason,band,trigger_kind,trigger_id,
	 fact_id,task_id,dismissed,opened,match_kind,confidence,verdict,deliver_after,created_at,expires_at
	 FROM memory_nudges WHERE band IN (` + strings.Join(ph, ",") +
		`) AND dismissed=0 AND created_at>=? AND expires_at>=? ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := d.sql.Query(q2, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNudgeRows(rows)
}

// CountLiveNudgesCreatedSince counts created-today-style budget usage:
// live (unexpired) nudges created at/after since, regardless of
// dismissal (budget counts creations, not visibility).
func (d *DB) CountLiveNudgesCreatedSince(since time.Time) int {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM memory_nudges WHERE created_at>=? AND expires_at>=?`,
		ts(since), ts(d.now())).Scan(&n)
	if err != nil {
		return 0
	}
	return n
}

// LatestLiveNudgeCreatedAt returns the newest live nudge creation time
// (zero when none) — the rolling-window budget anchor.
func (d *DB) LatestLiveNudgeCreatedAt() time.Time {
	var s sql.NullString
	err := d.sql.QueryRow(`SELECT MAX(created_at) FROM memory_nudges WHERE expires_at>=?`,
		ts(d.now())).Scan(&s)
	if err != nil || !s.Valid || s.String == "" {
		return time.Time{}
	}
	return ParseTS(s.String)
}

// SetNudgeVerdict sets the outcome verdict on one row (opened|dismissed|not_relevant).
func (d *DB) SetNudgeVerdict(id int64, verdict string) error {
	_, err := d.sql.Exec(`UPDATE memory_nudges SET verdict=? WHERE id=?`, verdict, id)
	return err
}

// SetNudgeDeliverAfter sets the quiet-release time on one row.
func (d *DB) SetNudgeDeliverAfter(id int64, t time.Time) error {
	v := ""
	if !t.IsZero() {
		v = t.UTC().Format(time.RFC3339)
	}
	_, err := d.sql.Exec(`UPDATE memory_nudges SET deliver_after=? WHERE id=?`, v, id)
	return err
}

// scanNudgeRows scans the v3.8 column list (old rows: new columns
// default to ”/0 when present; schema migration guarantees presence).
func scanNudgeRows(rows *sql.Rows) ([]MemoryNudge, error) {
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
