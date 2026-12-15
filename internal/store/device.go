package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// ---------- device signals (v3.3 Android integration) ----------
//
// The Android wrapper pushes real device state (screen on/off, charging,
// battery) that PRoot hides from the daemon. The latest reading is stored
// in the singleton device_signals row; every push also appends to
// device_events (capped). Freshness is enforced by callers: a reading
// older than the eco threshold is treated as unknown, never assumed.

func (d *DB) ensureDeviceSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS device_signals(
 id INTEGER PRIMARY KEY CHECK(id=1),
 screen_on INTEGER NOT NULL DEFAULT 0, charging INTEGER NOT NULL DEFAULT 0,
 battery_pct INTEGER NOT NULL DEFAULT -1, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS device_events(
 id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS device_notifications(
 id INTEGER PRIMARY KEY AUTOINCREMENT, pkg TEXT NOT NULL, title TEXT NOT NULL DEFAULT '',
 text TEXT NOT NULL DEFAULT '', posted_at TEXT NOT NULL);`)
	return err
}

// DeviceSignals is the latest wrapper-pushed device reading.
type DeviceSignals struct {
	ScreenOn   bool      `json:"screen_on"`
	Charging   bool      `json:"charging"`
	BatteryPct int       `json:"battery_pct"` // -1 unknown
	UpdatedAt  time.Time `json:"updated_at"`
}

// RecordDeviceSignals stores the latest reading and appends an event row.
func (d *DB) RecordDeviceSignals(sig DeviceSignals) error {
	now := ts(d.now())
	if sig.BatteryPct < -1 {
		sig.BatteryPct = -1
	}
	if sig.BatteryPct > 100 {
		sig.BatteryPct = 100
	}
	_, err := d.sql.Exec(`INSERT INTO device_signals(id,screen_on,charging,battery_pct,updated_at)
	 VALUES(1,?,?,?,?) ON CONFLICT(id) DO UPDATE SET screen_on=excluded.screen_on,
	 charging=excluded.charging, battery_pct=excluded.battery_pct, updated_at=excluded.updated_at`,
		boolInt(sig.ScreenOn), boolInt(sig.Charging), sig.BatteryPct, now)
	if err != nil {
		return err
	}
	kind := "screen_off"
	if sig.ScreenOn {
		kind = "screen_on"
	}
	if _, err := d.sql.Exec(`INSERT INTO device_events(kind,at) VALUES(?,?)`, kind, now); err != nil {
		return err
	}
	_, _ = d.sql.Exec(`DELETE FROM device_events WHERE id NOT IN (SELECT id FROM device_events ORDER BY id DESC LIMIT 500)`)
	return nil
}

// LatestDeviceSignals returns the newest stored reading (zero if none).
func (d *DB) LatestDeviceSignals() (DeviceSignals, error) {
	var sig DeviceSignals
	var screenOn, charging int
	var upd string
	err := d.sql.QueryRow(`SELECT screen_on,charging,battery_pct,updated_at FROM device_signals WHERE id=1`).
		Scan(&screenOn, &charging, &sig.BatteryPct, &upd)
	if err != nil {
		if err == sql.ErrNoRows {
			return DeviceSignals{}, nil
		}
		return sig, err
	}
	sig.ScreenOn = screenOn != 0
	sig.Charging = charging != 0
	sig.UpdatedAt = ParseTS(upd)
	return sig, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// DeviceNotification is one captured device notification (v3.3 listener).
type DeviceNotification struct {
	ID       int64     `json:"id"`
	Pkg      string    `json:"pkg"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	PostedAt time.Time `json:"posted_at"`
}

// RecordDeviceNotification stores a device notification unless muted.
// Keeps the newest 500 rows. Returns stored=false when muted.
func (d *DB) RecordDeviceNotification(pkg, title, text string, postTime time.Time, muted bool) (bool, error) {
	if pkg == "" {
		pkg = "unknown"
	}
	if muted {
		return false, nil
	}
	if postTime.IsZero() {
		postTime = d.now()
	}
	if _, err := d.sql.Exec(`INSERT INTO device_notifications(pkg,title,text,posted_at) VALUES(?,?,?,?)`,
		pkg, title, text, ts(postTime)); err != nil {
		return false, err
	}
	if _, err := d.sql.Exec(`DELETE FROM device_notifications WHERE id NOT IN (SELECT id FROM device_notifications ORDER BY id DESC LIMIT 500)`); err != nil {
		return true, err
	}
	return true, nil
}

// ListDeviceNotifications returns newest device notifications first.
func (d *DB) ListDeviceNotifications(limit int) ([]DeviceNotification, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.sql.Query(`SELECT id,pkg,title,text,posted_at FROM device_notifications ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceNotification
	for rows.Next() {
		var n DeviceNotification
		var posted string
		if err := rows.Scan(&n.ID, &n.Pkg, &n.Title, &n.Text, &posted); err != nil {
			return nil, err
		}
		n.PostedAt = ParseTS(posted)
		out = append(out, n)
	}
	return out, rows.Err()
}

// ---------- memory trust center (v3.5) ----------

func (d *DB) ensureTrustSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS memory_feedback(
 id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, target_id INTEGER NOT NULL,
 verdict INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS device_notif_state(
 notif_id INTEGER PRIMARY KEY, read INTEGER NOT NULL DEFAULT 0, handled INTEGER NOT NULL DEFAULT 0,
 updated_at TEXT NOT NULL);`)
	return err
}

// MutedPackages returns the daemon-side device-notification mute list
// (setting device_notif_mutes, JSON array).
func (d *DB) MutedPackages() []string {
	v, ok := d.GetSetting("device_notif_mutes")
	if !ok {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(v), &out) != nil {
		return nil
	}
	return out
}

func (d *DB) SetMutedPackages(pkgs []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range pkgs {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	b, _ := json.Marshal(out)
	return out, d.SetSetting("device_notif_mutes", string(b))
}

func (d *DB) DeviceCapturePaused() bool {
	v, ok := d.GetSetting("device_capture_paused")
	return ok && v == "1"
}

func (d *DB) SetDeviceCapturePaused(paused bool) error {
	v := "0"
	if paused {
		v = "1"
	}
	return d.SetSetting("device_capture_paused", v)
}

func (d *DB) IsPackageMuted(pkg string) bool {
	for _, p := range d.MutedPackages() {
		if p == pkg {
			return true
		}
	}
	// v3.7 timed mutes (setting device_notif_timed_mutes: pkg -> RFC3339 expiry).
	for p, exp := range d.TimedMutes() {
		if p == pkg && !exp.IsZero() && exp.After(d.now()) {
			return true
		}
	}
	return false
}

// TimedMutes returns active timed mutes (pkg -> expiry). Expired
// entries are pruned lazily on read.
func (d *DB) TimedMutes() map[string]time.Time {
	out := map[string]time.Time{}
	v, ok := d.GetSetting("device_notif_timed_mutes")
	if !ok {
		return out
	}
	var raw map[string]string
	if json.Unmarshal([]byte(v), &raw) != nil {
		return out
	}
	changed := false
	for p, exp := range raw {
		t := ParseTS(exp)
		if t.IsZero() || !t.After(d.now()) {
			changed = true
			continue
		}
		out[p] = t
	}
	if changed {
		b, _ := json.Marshal(out)
		_ = d.SetSetting("device_notif_timed_mutes", string(b))
	}
	return out
}

// SetTimedMute mutes one package until expiry (zero/indefinite clears timed entry).
func (d *DB) SetTimedMute(pkg string, until time.Time) error {
	pkg = strings.TrimSpace(pkg)
	if pkg == "" {
		return nil
	}
	mutes := d.TimedMutes()
	if until.IsZero() || !until.After(d.now()) {
		delete(mutes, pkg)
	} else {
		mutes[pkg] = until
	}
	raw := map[string]string{}
	for p, t := range mutes {
		raw[p] = ts(t)
	}
	b, _ := json.Marshal(raw)
	return d.SetSetting("device_notif_timed_mutes", string(b))
}

// DeviceCapturePausedUntil returns the pause expiry (zero = indefinite/none).
func (d *DB) DeviceCapturePausedUntil() time.Time {
	v, ok := d.GetSetting("device_capture_paused_until")
	if !ok {
		return time.Time{}
	}
	return ParseTS(v)
}

// SetDeviceCapturePausedUntil sets/clears the pause expiry setting.
func (d *DB) SetDeviceCapturePausedUntil(t time.Time) error {
	if t.IsZero() {
		return d.SetSetting("device_capture_paused_until", "")
	}
	return d.SetSetting("device_capture_paused_until", ts(t))
}

// DeviceNotifState returns read/handled flags for one row (defaults false).
func (d *DB) DeviceNotifState(id int64) (read, handled bool) {
	var r, h int
	err := d.sql.QueryRow(`SELECT read,handled FROM device_notif_state WHERE notif_id=?`, id).Scan(&r, &h)
	if err != nil {
		return false, false
	}
	return r != 0, h != 0
}

// SetDeviceNotifState upserts action state for a device notification.
func (d *DB) SetDeviceNotifState(id int64, read, handled bool) error {
	now := ts(d.now())
	_, err := d.sql.Exec(`INSERT INTO device_notif_state(notif_id,read,handled,updated_at) VALUES(?,?,?,?)
	 ON CONFLICT(notif_id) DO UPDATE SET read=excluded.read, handled=excluded.handled, updated_at=excluded.updated_at`,
		id, boolInt(read), boolInt(handled), now)
	return err
}

// ForgetDevicePackage deletes all device notifications for a package, plus
// their state rows. Returns deleted count. Facts/episodes are untouched.
func (d *DB) ForgetDevicePackage(pkg string) (int64, error) {
	if _, err := d.sql.Exec(`DELETE FROM device_notif_state WHERE notif_id IN (SELECT id FROM device_notifications WHERE pkg=?)`, pkg); err != nil {
		return 0, err
	}
	r, err := d.sql.Exec(`DELETE FROM device_notifications WHERE pkg=?`, pkg)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, nil
}

// PruneDeviceNotificationsOlderThan deletes rows posted before cutoff.
func (d *DB) PruneDeviceNotificationsOlderThan(cutoff time.Time) (int64, error) {
	cut := ts(cutoff)
	if _, err := d.sql.Exec(`DELETE FROM device_notif_state WHERE notif_id IN (SELECT id FROM device_notifications WHERE posted_at<?)`, cut); err != nil {
		return 0, err
	}
	r, err := d.sql.Exec(`DELETE FROM device_notifications WHERE posted_at<?`, cut)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, nil
}

// PruneNotificationsOlderThan deletes read inbox rows older than cutoff.
func (d *DB) PruneNotificationsOlderThan(cutoff time.Time) (int64, error) {
	r, err := d.sql.Exec(`DELETE FROM notifications WHERE read=1 AND created_at<?`, ts(cutoff))
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, nil
}

// ---------- recall feedback ----------

func (d *DB) RecordMemoryFeedback(kind string, targetID int64, verdict int, note string) error {
	if len(note) > 500 {
		note = note[:500]
	}
	_, err := d.sql.Exec(`INSERT INTO memory_feedback(kind,target_id,verdict,note,created_at) VALUES(?,?,?,?,?)`,
		kind, targetID, verdict, note, ts(d.now()))
	return err
}

// MemoryFeedbackCounts aggregates thumbs up/down for one target.
func (d *DB) MemoryFeedbackCounts(kind string, targetID int64) (up, down int) {
	rows, err := d.sql.Query(`SELECT verdict, COUNT(*) FROM memory_feedback WHERE kind=? AND target_id=? GROUP BY verdict`, kind, targetID)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	for rows.Next() {
		var v, n int
		if rows.Scan(&v, &n) == nil {
			if v > 0 {
				up = n
			} else if v < 0 {
				down = n
			}
		}
	}
	return up, down
}

// GetRelationByID exposes the single-fact lookup for correction flows.
func (d *DB) GetRelationByID(id int64) (*Relation, error) { return d.getRelation(id) }
