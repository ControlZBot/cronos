package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"cognos/internal/automation"
	"cognos/internal/store"
)

// ---------- device push API (v3.3 Android integration) ----------
//
// The wrapper pushes real device state the daemon cannot see under PRoot:
// screen on/off, charging, battery. POST /device/events is unauthenticated
// but loopback-only (same trust zone as the bridge + share ingest); a
// remote caller is rejected. Signals are freshness-bound: consumers
// (eco sampler, device_info) treat readings older than the threshold as
// unknown and fall back to sysfs readings — never fabricate.

const deviceSignalFreshFor = 5 * time.Minute

func isLoopbackOrEmpty(r *http.Request) bool {
	ra := r.RemoteAddr
	if ra == "" {
		return true // httptest / direct calls
	}
	host := ra
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	host = strings.Trim(host, "[]")
	return host == "127.0.0.1" || host == "::1"
}

// deviceEvents: POST {screen_on?, charging?, battery_pct?} — patch semantics:
// omitted fields keep their previous values.
func (s *Server) deviceEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	if !isLoopbackOrEmpty(r) {
		writeErr(w, 403, "forbidden", "device events are loopback-only")
		return
	}
	var body struct {
		ScreenOn   *bool `json:"screen_on"`
		Charging   *bool `json:"charging"`
		BatteryPct *int  `json:"battery_pct"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	prev, _ := s.DB.LatestDeviceSignals()
	firstReading := prev.UpdatedAt.IsZero()
	cur := prev
	if body.ScreenOn != nil {
		cur.ScreenOn = *body.ScreenOn
	}
	if body.Charging != nil {
		cur.Charging = *body.Charging
	}
	if body.BatteryPct != nil {
		cur.BatteryPct = *body.BatteryPct
	}
	changed := !firstReading && (cur.ScreenOn != prev.ScreenOn || cur.Charging != prev.Charging || cur.BatteryPct != prev.BatteryPct)
	if err := s.DB.RecordDeviceSignals(cur); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if changed {
		nowT := time.Now()
		_ = s.DB.RecordScreenTransition(cur.ScreenOn, cur.Charging, cur.BatteryPct, nowT)
		if !prev.ScreenOn && cur.ScreenOn {
			s.maybeWakeBrief(nowT)
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "transition": changed})
}

// deviceSignals: GET — latest wrapper reading + freshness verdict.
func (s *Server) deviceSignals(w http.ResponseWriter, r *http.Request) {
	st, fresh := s.deviceSample()
	writeJSON(w, 200, map[string]any{
		"screen_on":   st.ScreenOn,
		"charging":    st.Charging,
		"battery_pct": st.BatteryPct,
		"updated_at":  st.UpdatedAt.Format(time.RFC3339),
		"fresh":       fresh,
		"known":       !st.UpdatedAt.IsZero(),
	})
}

// deviceNotifications: POST {package,title,text,post_time_ms,muted} ingest
// from the wrapper's NotificationListenerService (loopback-only push).
func (s *Server) deviceNotifications(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only (GET /device/notifications/list)")
		return
	}
	if !isLoopbackOrEmpty(r) {
		writeErr(w, 403, "forbidden", "device notifications are loopback-only")
		return
	}
	var body struct {
		Pkg        string `json:"package"`
		Title      string `json:"title"`
		Text       string `json:"text"`
		PostTimeMs int64  `json:"post_time_ms"`
		Muted      bool   `json:"muted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	when := time.Time{}
	if body.PostTimeMs > 0 {
		when = time.UnixMilli(body.PostTimeMs)
	}
	// v3.5/v3.7 capture controls: global pause (timed pauses auto-resume
	// at expiry) + package mutes (timed ones expire daemon-side) win
	// over the wrapper flag. Honest reasons, nothing stored.
	paused := s.DB.DeviceCapturePaused()
	if paused {
		if exp := s.DB.DeviceCapturePausedUntil(); !exp.IsZero() && !exp.After(time.Now()) {
			_ = s.DB.SetDeviceCapturePaused(false)
			_ = s.DB.SetDeviceCapturePausedUntil(time.Time{})
			paused = false
		}
	}
	if paused || s.DB.IsPackageMuted(body.Pkg) || body.Muted {
		writeJSON(w, 200, map[string]any{"ok": true, "stored": false, "paused": paused, "muted": body.Muted || s.DB.IsPackageMuted(body.Pkg)})
		return
	}
	stored, err := s.DB.RecordDeviceNotification(body.Pkg, body.Title, body.Text, when, body.Muted)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if stored {
		// v3.7 proactive nudge (cheap entity match; deduped in store).
		go func() {
			// Best-effort id lookup for the trigger reference.
			var trigID int64
			if devs, err := s.DB.ListDeviceNotifications(5); err == nil && len(devs) > 0 {
				trigID = devs[0].ID
			}
			s.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", ID: trigID, Title: body.Title, Text: body.Text})
		}()
		s.fireAutoEvent(automation.Event{Kind: "notification", Detail: map[string]any{
			"source": "device", "package": body.Pkg, "title": body.Title,
		}})
	}
	writeJSON(w, 200, map[string]any{"ok": true, "stored": stored})
}

// deviceNotificationsList: GET recent device notifications (auth).
func (s *Server) deviceNotificationsList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.ListDeviceNotifications(50)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"device_notifications": rows})
}

// deviceSample returns the latest wrapper signals + freshness.
func (s *Server) deviceSample() (store.DeviceSignals, bool) {
	sig, _ := s.DB.LatestDeviceSignals()
	if sig.UpdatedAt.IsZero() {
		return sig, false
	}
	return sig, time.Since(sig.UpdatedAt) <= deviceSignalFreshFor
}
