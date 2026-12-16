package store

import (
	"database/sql"
	"time"
)

// LatestEpisodeAt returns the newest episode created_at across all sessions
// (eco idle detection). Zero time when the vault is empty.
func (d *DB) LatestEpisodeAt() (time.Time, error) {
	var s sql.NullString
	row := d.sql.QueryRow(`SELECT MAX(created_at) FROM episodes`)
	if err := row.Scan(&s); err != nil {
		return time.Time{}, err
	}
	if !s.Valid || s.String == "" {
		return time.Time{}, nil
	}
	return ParseTS(s.String), nil
}

// PendingEpisodeCount counts episodes not yet consolidated (id > cursor
// per session; sessions without a cursor row count from 0).
func (d *DB) PendingEpisodeCount() (int64, error) {
	var n int64
	row := d.sql.QueryRow(`
		SELECT COALESCE(SUM(cnt),0) FROM (
			SELECT (SELECT COUNT(*) FROM episodes e
					WHERE e.session_id=s.id AND e.id > COALESCE((SELECT last_episode_id FROM consolidation_cursor c WHERE c.session_id=s.id),0)) AS cnt
			FROM sessions s
		)`)
	if err := row.Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// SessionsWithPending returns session ids that have unconsolidated episodes
// (catch-up sweep targets).
func (d *DB) SessionsWithPending(limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.sql.Query(`
		SELECT s.id FROM sessions s
		WHERE EXISTS (SELECT 1 FROM episodes e
			WHERE e.session_id=s.id AND e.id > COALESCE((SELECT last_episode_id FROM consolidation_cursor c WHERE c.session_id=s.id),0))
		ORDER BY s.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// DeferredJobCount counts jobs whose last run was an eco/energy deferral.
func (d *DB) DeferredJobCount() (int64, error) {
	var n int64
	row := d.sql.QueryRow(`SELECT COUNT(*) FROM jobs WHERE last_status='deferred'`)
	if err := row.Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// SessionCreatedAt returns a session's creation time (clock: "this chat
// started …"). Zero when unknown.
func (d *DB) SessionCreatedAt(sessionID int64) (time.Time, error) {
	var s sql.NullString
	row := d.sql.QueryRow(`SELECT created_at FROM sessions WHERE id=?`, sessionID)
	if err := row.Scan(&s); err != nil {
		return time.Time{}, err
	}
	if !s.Valid || s.String == "" {
		return time.Time{}, nil
	}
	return ParseTS(s.String), nil
}
