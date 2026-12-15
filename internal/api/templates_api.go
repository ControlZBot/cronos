// One-tap templates (v3.6): pure data over existing job stores.
// Creation is idempotent by template name; conflicts are reported,
// never silently duplicated.
package api

import (
	"net/http"
	"strings"
	"time"

	"cognos/internal/store"
)

// nextWeeklyAt returns the next Sunday at hhmm (v3.9 weekly review).
func nextWeeklyAt(hhmm string) time.Time {
	now := time.Now()
	h, m := 18, 0
	if v, ok := parseHHMM(hhmm); ok {
		h, m = v/60, v%60
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	for t.Weekday() != time.Sunday || !t.After(now) {
		t = t.AddDate(0, 0, 1)
		if int(t.Weekday()) == 0 && t.YearDay() > now.YearDay()+8 {
			break
		}
	}
	return t
}

func nextDailyAt(hhmm string) time.Time {
	now := time.Now()
	parts := strings.Split(hhmm, ":")
	h, m := 7, 30
	if len(parts) == 2 {
		if v, ok := parseHHMM(hhmm); ok {
			h, m = v/60, v%60
		}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if !t.After(now) {
		t = t.Add(24 * time.Hour)
	}
	return t
}

// templateDefs describes the built-in one-tap setups.
func templateDefs() []map[string]any {
	return []map[string]any{
		{"id": "morning_brief", "name": "☀ Morning brief", "time": "07:30", "kind": "job", "desc": "Daily 07:30 briefing digest (nudges + inbox + jobs)."},
		{"id": "evening_wrap", "name": "🌇 Evening wrap", "time": "19:00", "kind": "job", "desc": "Daily 19:00 evening digest — same receipts as the morning brief (nudges, unread, failing/due jobs, released quiet-held)."},
		{"id": "bedtime_quiet", "name": "🌙 Bedtime quiet", "time": "21:30", "kind": "notify", "desc": "21:30 reminder to enable quiet hours (reminder only — eco unchanged until you toggle it; pair with the 19:00 Evening wrap for the day's last digest)."},
		{"id": "away_digest", "name": "📬 Away digest", "time": "on wake", "kind": "notify-on-wake", "desc": "Wake brief notification after longer screen-off gaps (daemon-side; see Memory → Capture)."},
		{"id": "weekly_review", "name": "🗓 Weekly review", "time": "Sun 18:00", "kind": "job", "desc": "Sunday 18:00 review digest — nudge acceptance, signal precision, decay events, quiet-held released, failing jobs (existing stats only)."},
	}
}

// templatesHandler GET list+state, POST {id} create (idempotent).
func (s *Server) templatesHandler(w http.ResponseWriter, r *http.Request) {
	defs := templateDefs()
	withState := func() []map[string]any {
		jobs, _ := s.DB.ListJobs()
		out := []map[string]any{}
		for _, d := range defs {
			name, _ := d["name"].(string)
			state := "not_set_up"
			detail := ""
			for _, j := range jobs {
				if j.Name == name {
					state = "set_up"
					if !j.NextRunAt.IsZero() {
						detail = "next " + j.NextRunAt.Format("Mon 15:04")
					} else if j.ScheduleExpr != "" {
						detail = j.ScheduleExpr
					}
					break
				}
			}
			if d["id"] == "away_digest" {
				// Wake briefs are daemon-side (threshold setting exists).
				if _, ok := s.DB.GetSetting(awayBriefSetting); ok {
					state = "set_up"
					detail = "threshold " + itoaMin(s.awayBriefMinMinutes()) + " min"
				}
			}
			m := map[string]any{}
			for k, v := range d {
				m[k] = v
			}
			m["state"] = state
			if detail != "" {
				m["detail"] = detail
			}
			out = append(out, m)
		}
		return out
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"templates": withState()})
	case http.MethodPost:
		var body struct {
			ID string `json:"id"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		for _, t := range withState() {
			if t["id"] != body.ID {
				continue
			}
			if t["state"] == "set_up" {
				det, _ := t["detail"].(string)
				writeJSON(w, 200, map[string]any{"ok": true, "already": true, "message": "already set up" + suffixSpace(det), "template": t})
				return
			}
			switch body.ID {
			case "morning_brief":
				at := nextDailyAt("07:30")
				id, err := s.DB.CreateJob(store.Job{
					Name: t["name"].(string), ScheduleKind: "daily", ScheduleExpr: "07:30",
					Action: "morning_briefing", Enabled: true, NextRunAt: at,
				})
				if err != nil {
					writeErr(w, 500, "db_error", err.Error())
					return
				}
				s.audit("template_created", map[string]any{"id": body.ID, "job_id": id})
				writeJSON(w, 200, map[string]any{"ok": true, "job_id": id, "message": "Morning brief set for 07:30 daily (first " + at.Format("Mon 15:04") + ")", "template": t})
				return
			case "evening_wrap":
				at := nextDailyAt("19:00")
				id, err := s.DB.CreateJob(store.Job{
					Name: t["name"].(string), ScheduleKind: "daily", ScheduleExpr: "19:00",
					Action: "evening_briefing", Enabled: true, NextRunAt: at,
				})
				if err != nil {
					writeErr(w, 500, "db_error", err.Error())
					return
				}
				s.audit("template_created", map[string]any{"id": body.ID, "job_id": id})
				writeJSON(w, 200, map[string]any{"ok": true, "job_id": id, "message": "Evening wrap set for 19:00 daily (first " + at.Format("Mon 15:04") + ")", "template": t})
				return
			case "bedtime_quiet":
				at := nextDailyAt("21:30")
				id, err := s.DB.CreateJob(store.Job{
					Name: t["name"].(string), ScheduleKind: "daily", ScheduleExpr: "21:30",
					Action: "notify", Enabled: true, NextRunAt: at,
				})
				if err != nil {
					writeErr(w, 500, "db_error", err.Error())
					return
				}
				s.audit("template_created", map[string]any{"id": body.ID, "job_id": id, "kind": "notify-only"})
				writeJSON(w, 200, map[string]any{"ok": true, "job_id": id, "message": "Bedtime reminder set for 21:30 daily — reminder only; enable quiet hours in Vault → Eco to go quiet automatically", "template": t})
				return
			case "away_digest":
				if err := s.DB.SetSetting(awayBriefSetting, "30"); err != nil {
					writeErr(w, 500, "db_error", err.Error())
					return
				}
				s.audit("template_created", map[string]any{"id": body.ID, "kind": "wake-brief"})
				writeJSON(w, 200, map[string]any{"ok": true, "message": "Away digest on: wake brief after ≥30 min with the screen off (daemon-side)", "template": t})
				return
			case "weekly_review":
				at := nextWeeklyAt("18:00")
				id, err := s.DB.CreateJob(store.Job{
					Name: t["name"].(string), ScheduleKind: "cron", ScheduleExpr: "0 18 * * 0",
					Action: "weekly_review", Enabled: true, NextRunAt: at,
				})
				if err != nil {
					writeErr(w, 500, "db_error", err.Error())
					return
				}
				s.audit("template_created", map[string]any{"id": body.ID, "job_id": id})
				writeJSON(w, 200, map[string]any{"ok": true, "job_id": id, "message": "Weekly review set for Sundays 18:00 (first " + at.Format("Mon 15:04") + ")", "template": t})
				return
			}
		}
		writeErr(w, 400, "bad_template", "unknown template id")
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

func suffixSpace(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

func itoaMin(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
