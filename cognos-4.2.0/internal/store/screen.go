package store

import (
	"database/sql"
	"time"
)

// ---------- screen transitions (v3.6 time awareness) ----------
//
// The wrapper pushes signals every minute; only *changes* are recorded
// here. This log is the primitive behind away briefs: how long the
// screen was off, and what landed while it was off. The first-ever
// reading records nothing (no fabricated pre-history).

func (d *DB) ensureScreenSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS screen_events(
 id INTEGER PRIMARY KEY AUTOINCREMENT, screen_on INTEGER NOT NULL DEFAULT 0,
 charging INTEGER NOT NULL DEFAULT 0, battery_pct INTEGER NOT NULL DEFAULT -1,
 at TEXT NOT NULL);`)
	return err
}

// ScreenEvent is one recorded screen/charging/battery change.
type ScreenEvent struct {
	ID         int64     `json:"id"`
	ScreenOn   bool      `json:"screen_on"`
	Charging   bool      `json:"charging"`
	BatteryPct int       `json:"battery_pct"`
	At         time.Time `json:"at"`
}

// RecordScreenTransition appends one transition at the given time
// (daemon receipt time in production; explicit times in tests).
func (d *DB) RecordScreenTransition(on, charging bool, pct int, at time.Time) error {
	if pct < -1 {
		pct = -1
	}
	if pct > 100 {
		pct = 100
	}
	if _, err := d.sql.Exec(`INSERT INTO screen_events(screen_on,charging,battery_pct,at) VALUES(?,?,?,?)`,
		boolInt(on), boolInt(charging), pct, ts(at)); err != nil {
		return err
	}
	_, _ = d.sql.Exec(`DELETE FROM screen_events WHERE id NOT IN (SELECT id FROM screen_events ORDER BY id DESC LIMIT 5000)`)
	return nil
}

// ScreenTransitionsSince returns transitions at/after t, oldest first.
func (d *DB) ScreenTransitionsSince(t time.Time) ([]ScreenEvent, error) {
	rows, err := d.sql.Query(`SELECT id,screen_on,charging,battery_pct,at FROM screen_events
	 WHERE at>=? ORDER BY at ASC, id ASC`, ts(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanScreenEvents(rows)
}

// LatestScreenTransitions returns the newest n transitions, oldest first.
func (d *DB) LatestScreenTransitions(n int) ([]ScreenEvent, error) {
	if n <= 0 {
		n = 50
	}
	rows, err := d.sql.Query(`SELECT id,screen_on,charging,battery_pct,at FROM screen_events
	 ORDER BY at DESC, id DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanScreenEvents(rows)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func scanScreenEvents(rows *sql.Rows) ([]ScreenEvent, error) {
	var out []ScreenEvent
	for rows.Next() {
		var e ScreenEvent
		var on, ch int
		var at string
		if err := rows.Scan(&e.ID, &on, &ch, &e.BatteryPct, &at); err != nil {
			return nil, err
		}
		e.ScreenOn = on != 0
		e.Charging = ch != 0
		e.At = ParseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}
