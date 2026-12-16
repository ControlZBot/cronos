// Quiet hours (v3.6): settings-backed night window that puts Eco auto
// into sentinel between start and end (overnight supported). Manual
// modes always win; always_on is never overridden.
package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const quietHoursSetting = "quiet_hours"

// QuietHours is the stored window (HH:MM local, overnight allowed).
type QuietHours struct {
	Enabled bool   `json:"enabled"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

// loadQuietHours reads the setting (zero value = disabled-default window).
func (s *Server) loadQuietHours() QuietHours {
	qh := QuietHours{Enabled: false, Start: "21:30", End: "07:00"}
	v, ok := s.DB.GetSetting(quietHoursSetting)
	if !ok {
		return qh
	}
	var raw QuietHours
	if json.Unmarshal([]byte(v), &raw) == nil {
		if raw.Start != "" {
			qh.Start = raw.Start
		}
		if raw.End != "" {
			qh.End = raw.End
		}
		qh.Enabled = raw.Enabled
	}
	return qh
}

func parseHHMM(v string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(v), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// InQuietWindow reports whether t falls inside [start,end). Overnight
// windows (start > end) wrap past midnight. Invalid config = false.
func (qh QuietHours) InWindow(t time.Time) bool {
	if !qh.Enabled {
		return false
	}
	start, ok1 := parseHHMM(qh.Start)
	end, ok2 := parseHHMM(qh.End)
	if !ok1 || !ok2 || start == end {
		return false
	}
	cur := t.Hour()*60 + t.Minute()
	if start < end {
		return cur >= start && cur < end
	}
	return cur >= start || cur < end
}

// quietHoursActive is the sampler-facing verdict (enabled + in window).
func (s *Server) quietHoursActive() bool { return s.loadQuietHours().InWindow(time.Now()) }

// quietHoursHandler GET|POST /api/v1/eco/quiet-hours
// POST {enabled?, start?, end?} updates only given fields; validates HH:MM.
func (s *Server) quietHoursHandler(w http.ResponseWriter, r *http.Request) {
	qh := s.loadQuietHours()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"enabled": qh.Enabled, "start": qh.Start, "end": qh.End, "active_now": qh.InWindow(time.Now())})
	case http.MethodPost:
		var body struct {
			Enabled *bool  `json:"enabled,omitempty"`
			Start   string `json:"start,omitempty"`
			End     string `json:"end,omitempty"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		if body.Enabled != nil {
			qh.Enabled = *body.Enabled
		}
		if body.Start != "" {
			if _, ok := parseHHMM(body.Start); !ok {
				writeErr(w, 400, "bad_time", "start must be HH:MM")
				return
			}
			qh.Start = body.Start
		}
		if body.End != "" {
			if _, ok := parseHHMM(body.End); !ok {
				writeErr(w, 400, "bad_time", "end must be HH:MM")
				return
			}
			qh.End = body.End
		}
		b, _ := json.Marshal(qh)
		if err := s.DB.SetSetting(quietHoursSetting, string(b)); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("quiet_hours_set", map[string]any{"enabled": qh.Enabled, "start": qh.Start, "end": qh.End})
		writeJSON(w, 200, map[string]any{"enabled": qh.Enabled, "start": qh.Start, "end": qh.End, "active_now": qh.InWindow(time.Now())})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}
