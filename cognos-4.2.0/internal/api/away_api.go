// Away brief + clock honesty (v3.6): what happened while the screen was
// off, computed from the screen-transition log + stored rows. Unknown
// screen state is reported as unknown - never "nothing happened".
package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cognos/internal/store"
)

const awayBriefSetting = "away_brief_min_minutes"

// awayBriefMinMinutes returns the wake-brief threshold (5..1440, default 30).
func (s *Server) awayBriefMinMinutes() int {
	v, ok := s.DB.GetSetting(awayBriefSetting)
	if !ok {
		return 30
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 5 {
		return 5
	}
	if n > 1440 {
		return 1440
	}
	return n
}

// formatDuration renders a duration in plain text ("3h 12m", "45m", "<1m").
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return "<1m"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

// awaySection computes the away digest (shared by /away and /today).
func (s *Server) awaySection() map[string]any {
	out := map[string]any{"status": "unknown"}
	evs, err := s.DB.LatestScreenTransitions(200)
	if err != nil || len(evs) == 0 {
		out["reason"] = "no screen transitions recorded yet"
		return out
	}
	var lastOff, lastOn *store.ScreenEvent
	for i := range evs {
		e := evs[i]
		if e.ScreenOn {
			lastOn = &evs[i]
		} else {
			lastOff = &evs[i]
		}
	}
	if lastOff == nil {
		out["reason"] = "screen has never been seen off"
		if lastOn != nil {
			out["last_screen_on_at"] = lastOn.At.Format(time.RFC3339)
		}
		return out
	}
	out["last_screen_off_at"] = lastOff.At.Format(time.RFC3339)
	if lastOn != nil {
		out["last_screen_on_at"] = lastOn.At.Format(time.RFC3339)
	}
	// Away window: the last off->on span (or off->now when still off).
	end := time.Now()
	if lastOn != nil && lastOn.At.After(lastOff.At) {
		end = lastOn.At
	}
	away := end.Sub(lastOff.At)
	if away < 0 {
		away = 0
	}
	out["status"] = "ok"
	out["away_minutes"] = int(away.Minutes())
	out["away_text"] = formatDuration(away)
	out["currently_off"] = lastOn == nil || !lastOn.At.After(lastOff.At)

	// Everything that landed while the screen was off.
	devs, _ := s.DB.ListDeviceNotifications(200)
	byPkg := map[string]int{}
	devCount := 0
	newestDev := []map[string]any{}
	for _, n := range devs {
		if n.PostedAt.After(lastOff.At) && !n.PostedAt.After(end) {
			devCount++
			byPkg[n.Pkg]++
			if len(newestDev) < 5 {
				newestDev = append(newestDev, map[string]any{"pkg": n.Pkg, "title": capText(n.Title, 120), "posted_at": n.PostedAt.Format(time.RFC3339)})
			}
		}
	}
	out["device_notifications"] = map[string]any{"count": devCount, "by_package": byPkg, "recent": newestDev}

	inboxCount := 0
	if ns, err := s.DB.ListNotifications(100, false); err == nil {
		for _, n := range ns {
			if at := store.ParseTS(n.CreatedAt); at.After(lastOff.At) && !at.After(end) {
				inboxCount++
			}
		}
	}
	out["inbox_notifications"] = inboxCount

	failed := 0
	if jobs, err := s.DB.ListJobs(); err == nil {
		for _, j := range jobs {
			if (j.LastStatus == "error" || j.LastStatus == "failed") && j.LastRunAt.After(lastOff.At) && !j.LastRunAt.After(end) {
				failed++
			}
		}
	}
	out["failed_jobs"] = failed

	facts := 0
	if rels, err := s.DB.ListRelations(200, true); err == nil {
		for _, r := range rels {
			if at := store.ParseTS(r.CreatedAt); at.After(lastOff.At) && !at.After(end) {
				facts++
			}
		}
	}
	out["facts_learned"] = facts
	out["recent_device_notifications"] = newestDev
	return out
}

// awayHTTP GET /api/v1/away
func (s *Server) awayHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	writeJSON(w, 200, s.awaySection())
}

// maybeWakeBrief creates the deduped wake notification. Called on a
// recorded off->on transition. Threshold-gated; silent when no work.
func (s *Server) maybeWakeBrief(nowT time.Time) {
	sec := s.awaySection()
	if sec["status"] != "ok" {
		return
	}
	mins, _ := sec["away_minutes"].(int)
	if mins < s.awayBriefMinMinutes() {
		return
	}
	unread, _ := s.DB.UnreadNotificationCount()
	devCount := 0
	if dn, ok := sec["device_notifications"].(map[string]any); ok {
		devCount, _ = dn["count"].(int)
	}
	failed, _ := sec["failed_jobs"].(int)
	if unread == 0 && devCount == 0 && failed == 0 {
		return
	}
	// Dedupe: a wake brief for this off-window already exists? (same
	// off-start ⇒ same brief; a later, longer away gets its own.)
	offAtStr, _ := sec["last_screen_off_at"].(string)
	offAt, _ := time.Parse(time.RFC3339, offAtStr)
	if ns, err := s.DB.ListNotifications(50, false); err == nil {
		for _, n := range ns {
			if n.Kind == "away_brief" {
				if at := store.ParseTS(n.CreatedAt); !offAt.IsZero() && at.After(offAt) {
					return
				}
			}
		}
	}
	parts := []string{}
	if devCount > 0 {
		parts = append(parts, fmt.Sprintf("%d device notification(s)", devCount))
	}
	if unread > 0 {
		parts = append(parts, fmt.Sprintf("%d unread inbox item(s)", unread))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failing job(s)", failed))
	}
	// v3.8 natural-break delivery: up to 3 digest/break nudges ride
	// the wake brief instead of interrupting while the user is busy.
	// Quiet-held rows released after their window count too.
	wakeNudges, _ := s.DB.ListMemoryNudgesBands([]string{"break", "digest"}, nowT.Add(-48*time.Hour), 3)
	quietNudges, _ := s.DB.ListMemoryNudgesBands([]string{"quiet"}, nowT.Add(-48*time.Hour), 500)
	released := 0
	for _, n := range quietNudges {
		if !n.DeliverAfter.IsZero() && !n.DeliverAfter.After(nowT) {
			released++
		}
	}
	if released > 0 {
		parts = append(parts, fmt.Sprintf("%d quiet-held nudge(s) released", released))
	}
	body := fmt.Sprintf("Away %v. %s while you were gone - tap Today in Chat for details.", sec["away_text"], strings.Join(parts, ", "))
	if len(wakeNudges) > 0 {
		body += "\nRelated:"
		for _, n := range wakeNudges {
			body += fmt.Sprintf("\n- %s — %s", capText(n.Title, 80), capText(n.Reason, 160))
		}
	}
	s.notify("☀ While you were away", body, "away_brief")
	// v3.7: wake-time proactive pass (cheap; deduped). Scans the newest
	// few device notifications captured during the away window.
	if dn, ok := sec["device_notifications"].(map[string]any); ok {
		if recent, ok := dn["recent"].([]map[string]any); ok {
			for _, rn := range recent {
				title, _ := rn["title"].(string)
				s.maybeNudgeForTrigger(nudgeTrigger{Kind: "device_notification", Title: title, Text: title})
			}
		}
	}
	s.audit("away_brief", map[string]any{"away_minutes": mins, "device": devCount, "unread": unread, "failed": failed})
}

// clockSkewFromPing extracts phone-minus-daemon skew (seconds) from a
// bridge ping carrying time_ms. ok=false when absent/unparseable.
func clockSkewFromPing(ping map[string]any, nowMs int64) (int64, bool) {
	raw, ok := ping["time_ms"]
	if !ok {
		return 0, false
	}
	var ms int64
	switch v := raw.(type) {
	case float64:
		ms = int64(v)
	case int64:
		ms = v
	case int:
		ms = int64(v)
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, false
		}
		ms = n
	default:
		return 0, false
	}
	if ms <= 0 {
		return 0, false
	}
	return (ms - nowMs) / 1000, true
}

// formatClockSkew renders skew seconds for humans.
func formatClockSkew(sec int64) string {
	if sec < 0 {
		sec = -sec
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%dh %dm", sec/3600, (sec%3600)/60)
}
