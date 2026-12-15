package store

// v4 proactive journal: every evaluation is recorded (interrupt / batch /
// silent) so the user can audit why cognos did — or did not — message.
// Settings live here too: autonomy level + daily interrupt cap + mutes.

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// ProactiveDecision is one journal row.
type ProactiveDecision struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Reason   string    `json:"reason"` // calendar_soon|quiet_released|stale_fact|failing_jobs|decay_surfaced|charge_window
	Title    string    `json:"title"`
	Evidence string    `json:"evidence"`
	Outcome  string    `json:"outcome"` // interrupt|batched|silent
	Score    float64   `json:"score"`
	Detail   string    `json:"detail,omitempty"`
}

const proactiveSetting = "proactive_v4"

// ProactiveSettings: autonomy silent|digest (default)|proactive.
type ProactiveSettings struct {
	Level        string   `json:"level"` // silent|digest|proactive
	MaxInterrupt int      `json:"max_interrupt_per_day"`
	MutedReasons []string `json:"muted_reasons,omitempty"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

// DefaultProactiveSettings: digest-only (batch, never interrupt) until the
// user opts in. MaxInterrupt defaults to 3.
func DefaultProactiveSettings() ProactiveSettings {
	return ProactiveSettings{Level: "digest", MaxInterrupt: 3}
}

func (d *DB) GetProactiveSettings() ProactiveSettings {
	s := DefaultProactiveSettings()
	if v, ok := d.GetSetting(proactiveSetting); ok {
		_ = json.Unmarshal([]byte(v), &s)
	}
	if s.Level == "" {
		s.Level = "digest"
	}
	if s.MaxInterrupt <= 0 {
		s.MaxInterrupt = 3
	}
	return s
}

func (d *DB) SetProactiveSettings(s ProactiveSettings) error {
	if s.Level != "silent" && s.Level != "digest" && s.Level != "proactive" {
		s.Level = "digest"
	}
	if s.MaxInterrupt < 0 {
		s.MaxInterrupt = 0
	}
	if s.MaxInterrupt > 20 {
		s.MaxInterrupt = 20
	}
	s.UpdatedAt = ts(d.now())
	b, _ := json.Marshal(s)
	return d.SetSetting(proactiveSetting, string(b))
}

// MuteProactiveReason adds a mute (idempotent).
func (d *DB) MuteProactiveReason(reason string) error {
	s := d.GetProactiveSettings()
	for _, r := range s.MutedReasons {
		if r == reason {
			return nil
		}
	}
	s.MutedReasons = append(s.MutedReasons, reason)
	return d.SetProactiveSettings(s)
}

func (d *DB) proactiveMuted(reason string) bool {
	for _, r := range d.GetProactiveSettings().MutedReasons {
		if strings.EqualFold(r, reason) {
			return true
		}
	}
	return false
}

// ensureProactiveSchema creates the journal table (additive).
func (d *DB) ensureProactiveSchema() error {
	_, err := d.sql.Exec(`CREATE TABLE IF NOT EXISTS proactive_journal(
		id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '', evidence TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL DEFAULT 'silent',
		score REAL NOT NULL DEFAULT 0, detail TEXT NOT NULL DEFAULT '')`)
	return err
}

// RecordProactiveDecision appends one journal row (detail capped).
func (d *DB) RecordProactiveDecision(dec ProactiveDecision) (int64, error) {
	if err := d.ensureProactiveSchema(); err != nil {
		return 0, err
	}
	if dec.At.IsZero() {
		dec.At = d.now()
	}
	if len(dec.Detail) > 2000 {
		dec.Detail = dec.Detail[:2000]
	}
	r, err := d.sql.Exec(`INSERT INTO proactive_journal(at,reason,title,evidence,outcome,score,detail)
		VALUES(?,?,?,?,?,?,?)`, ts(dec.At), dec.Reason, dec.Title, dec.Evidence, dec.Outcome, dec.Score, dec.Detail)
	if err != nil {
		return 0, err
	}
	// v4.1 bug-sweep: bounded journal — keep newest 5000 rows so a chatty
	// evaluator can't grow the DB without limit. (Audit log is separate
	// and uncapped by design; journal is a rolling window.)
	_, _ = d.sql.Exec(`DELETE FROM proactive_journal WHERE id NOT IN (SELECT id FROM proactive_journal ORDER BY id DESC LIMIT 5000)`)
	return r.LastInsertId()
}

// ListProactiveJournal returns newest first (limit capped 200).
func (d *DB) ListProactiveJournal(limit int) ([]ProactiveDecision, error) {
	if err := d.ensureProactiveSchema(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT id,at,reason,title,evidence,outcome,score,detail FROM proactive_journal ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProactiveDecision
	for rows.Next() {
		var dec ProactiveDecision
		var at string
		if err := rows.Scan(&dec.ID, &at, &dec.Reason, &dec.Title, &dec.Evidence, &dec.Outcome, &dec.Score, &dec.Detail); err != nil {
			return nil, err
		}
		dec.At = ParseTS(at)
		out = append(out, dec)
	}
	return out, rows.Err()
}

// ProactiveInterruptsToday counts interrupts since local midnight (cap check).
func (d *DB) ProactiveInterruptsToday() (int, error) {
	if err := d.ensureProactiveSchema(); err != nil {
		return 0, err
	}
	now := d.now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM proactive_journal WHERE outcome='interrupt' AND at>=?`, ts(start)).Scan(&n)
	return n, err
}

// ProactiveReasonMuted reports whether a reason is muted.
func (d *DB) ProactiveReasonMuted(reason string) bool { return d.proactiveMuted(reason) }

// RecentProactiveDecisions is a sorted convenience for UI (newest first).
func (d *DB) RecentProactiveDecisions(limit int) []ProactiveDecision {
	rows, _ := d.ListProactiveJournal(limit)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].At.After(rows[j].At) })
	return rows
}
