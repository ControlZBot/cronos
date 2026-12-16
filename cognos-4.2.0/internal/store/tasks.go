package store

import (
	"database/sql"
	"time"
)

// ---------- one-sentence tasks (v3.2) ----------
//
// Charging tasks wait for plug-in (eco catch-up runs them even if the user
// never opens a chat). Reminders are ordinary jobs at a fixed time. Watchers
// are event automations. All are plain rows — visible/editable in Auto.

// EnsureTasksSchema creates the charging_tasks table (idempotent; additive,
// older binaries ignore it). Called from DB.Open.
func (d *DB) ensureTasksSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS charging_tasks(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE,
 action TEXT NOT NULL, payload TEXT NOT NULL DEFAULT '{}',
 status TEXT NOT NULL DEFAULT 'pending', last_error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, ran_at TEXT);`)
	return err
}

// ChargingTask is one plug-in-deferred unit of work.
type ChargingTask struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Action    string    `json:"action"`
	Payload   string    `json:"payload"`
	Status    string    `json:"status"` // pending|done|error
	LastError string    `json:"last_error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	RanAt     time.Time `json:"ran_at,omitempty"`
}

// UpsertChargingTask inserts (or resets to pending) a task by name.
func (d *DB) UpsertChargingTask(t ChargingTask) (int64, error) {
	_, err := d.sql.Exec(`INSERT INTO charging_tasks(name,action,payload,status,created_at)
	 VALUES(?,?,?,'pending',?) ON CONFLICT(name) DO UPDATE SET action=excluded.action,
	 payload=excluded.payload, status='pending', last_error='', ran_at=NULL`,
		t.Name, t.Action, t.Payload, ts(d.now()))
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.sql.QueryRow(`SELECT id FROM charging_tasks WHERE name=?`, t.Name).Scan(&id)
	return id, err
}

// PendingChargingTasks lists pending tasks in creation order.
func (d *DB) PendingChargingTasks(limit int) ([]ChargingTask, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(`SELECT id,name,action,payload,status,last_error,created_at,COALESCE(ran_at,'') FROM charging_tasks WHERE status='pending' ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChargingTask
	for rows.Next() {
		var t ChargingTask
		var created, ran string
		if err := rows.Scan(&t.ID, &t.Name, &t.Action, &t.Payload, &t.Status, &t.LastError, &created, &ran); err != nil {
			return nil, err
		}
		t.CreatedAt = ParseTS(created)
		if ran != "" {
			t.RanAt = ParseTS(ran)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// PendingChargingTaskCount is the eco status counter.
func (d *DB) PendingChargingTaskCount() (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM charging_tasks WHERE status='pending'`).Scan(&n)
	return n, err
}

// MarkChargingTask records a task outcome.
func (d *DB) MarkChargingTask(id int64, status, errStr string) error {
	_, err := d.sql.Exec(`UPDATE charging_tasks SET status=?, last_error=?, ran_at=? WHERE id=?`,
		status, errStr, ts(d.now()), id)
	return err
}

// ListChargingTasks returns recent tasks of any status (Auto deck honesty).
func (d *DB) ListChargingTasks(limit int) ([]ChargingTask, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(`SELECT id,name,action,payload,status,last_error,created_at,COALESCE(ran_at,'') FROM charging_tasks ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChargingTask
	for rows.Next() {
		var t ChargingTask
		var created, ran string
		if err := rows.Scan(&t.ID, &t.Name, &t.Action, &t.Payload, &t.Status, &t.LastError, &created, &ran); err != nil {
			return nil, err
		}
		t.CreatedAt = ParseTS(created)
		if ran != "" {
			t.RanAt = ParseTS(ran)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

var _ = sql.ErrNoRows
