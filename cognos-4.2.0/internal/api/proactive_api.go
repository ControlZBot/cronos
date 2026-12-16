package api

// v4 proactive companion: evaluates triggers (calendar horizon, quiet-held
// releases, stale facts, failing jobs, decay-surfaced facts, charge
// windows) and decides interrupt | batch | silent. Every decision is
// journalled. Default posture is digest-only (batch); interrupts require
// the proactive level + remaining daily budget + unmuted reason.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cognos/internal/store"
)

// proactiveCandidate is one scored trigger before the outcome gate.
type proactiveCandidate struct {
	Reason   string
	Title    string
	Evidence string
	Score    float64 // 0..1-ish; ≥0.8 interrupt-eligible, 0.4.. batch, below silent
}

// evaluateProactive runs one full sweep and journals every candidate.
// Returns the decisions made (for tests/debug). Safe to call on a timer.
func (s *Server) evaluateProactive(ctx context.Context) []store.ProactiveDecision {
	settings := s.DB.GetProactiveSettings()
	now := time.Now()
	var cands []proactiveCandidate
	sig, fresh := s.deviceSample()
	_ = fresh

	// 1) Calendar horizon (bridge): event within 60m scores high.
	if evs, err := s.upcomingCalendar(ctx, 1); err == nil && len(evs) > 0 {
		ev := evs[0]
		when, _ := ev["start"].(string)
		title, _ := ev["title"].(string)
		if title != "" {
			cands = append(cands, proactiveCandidate{
				Reason: "calendar_soon", Title: "Coming up: " + title,
				Evidence: "calendar event at " + when, Score: 0.9,
			})
		}
	}
	// 2) Quiet-held nudges released (count > 0).
	if rows, err := s.DB.ListMemoryNudges(100, false); err == nil {
		held := 0
		for _, n := range rows {
			if effectiveNudgeBand(n, now) == "quiet" {
				held++
			}
		}
		if held > 0 {
			cands = append(cands, proactiveCandidate{
				Reason: "quiet_released", Title: fmt.Sprintf("%d quiet-held nudge(s) ready", held),
				Evidence: "quiet-held nudges awaiting digest release", Score: 0.55,
			})
		}
	}
	// 3) Failing jobs.
	if jobs, err := s.DB.ListJobs(); err == nil {
		var failed []string
		for _, j := range jobs {
			if j.LastStatus == "error" || j.LastStatus == "failed" {
				failed = append(failed, j.Name)
			}
		}
		if len(failed) > 0 {
			cands = append(cands, proactiveCandidate{
				Reason: "failing_jobs", Title: fmt.Sprintf("%d job(s) failing", len(failed)),
				Evidence: "jobs: " + strings.Join(failed, ", "), Score: 0.7,
			})
		}
	}
	// 4) Decay-surfaced facts (recent decay events worth surfacing).
	var decayed7d int
	_ = s.DB.SQL().QueryRow(`SELECT COUNT(*) FROM memory_events WHERE event_type='decayed' AND created_at>=?`,
		now.Add(-7*24*time.Hour).Format("2006-01-02T15:04:05Z")).Scan(&decayed7d)
	if decayed7d >= 5 {
		cands = append(cands, proactiveCandidate{
			Reason: "decay_surfaced", Title: fmt.Sprintf("%d fact(s) faded this week", decayed7d),
			Evidence: "decay events (7d) reached threshold", Score: 0.45,
		})
	}
	// 5) Charge window: plugged in + pending charging tasks → catch-up note.
	if sig.Charging {
		if n, err := s.DB.PendingChargingTaskCount(); err == nil && n > 0 {
			cands = append(cands, proactiveCandidate{
				Reason: "charge_window", Title: "Plugged in — catch-up can run",
				Evidence: fmt.Sprintf("%d charging-pending task(s)", n), Score: 0.6,
			})
		}
	}
	// 6) Stale facts needing confirmation (old, high-salience, unpinned).
	if stale, err := s.DB.StaleFactsForConfirmation(5); err == nil && len(stale) > 0 {
		r := stale[0]
		cands = append(cands, proactiveCandidate{
			Reason: "stale_fact", Title: "Confirm: " + r.Subject + " " + r.Predicate + " " + r.Object,
			Evidence: "fact not accessed recently (last " + staleAgeText(r, now) + ")", Score: 0.5,
		})
	}

	interruptsToday, _ := s.DB.ProactiveInterruptsToday()
	var out []store.ProactiveDecision
	for _, c := range cands {
		dec := store.ProactiveDecision{At: now, Reason: c.Reason, Title: c.Title, Evidence: c.Evidence, Score: c.Score}
		muted := s.DB.ProactiveReasonMuted(c.Reason)
		switch {
		case settings.Level == "silent" || muted:
			dec.Outcome = "silent"
			dec.Detail = "autonomy=silent or reason muted"
		case c.Score >= 0.8 && settings.Level == "proactive" && interruptsToday < settings.MaxInterrupt:
			dec.Outcome = "interrupt"
			dec.Detail = "because: " + c.Evidence
			s.notify("cognos · "+c.Title, c.Evidence+" ("+dec.Detail+")", "proactive")
			interruptsToday++
		case c.Score >= 0.8:
			dec.Outcome = "batched"
			dec.Detail = "interrupt-eligible but level/cap gate → batched into next digest"
		case c.Score >= 0.4:
			dec.Outcome = "batched"
			dec.Detail = "batched into next digest"
		default:
			dec.Outcome = "silent"
			dec.Detail = "below threshold"
		}
		if _, err := s.DB.RecordProactiveDecision(dec); err != nil {
			// Journal failure must never break the sweep; log via audit.
			s.audit("proactive_journal_failed", map[string]any{"error": err.Error(), "reason": c.Reason})
		}
		out = append(out, dec)
	}
	return out
}

func staleAgeText(r store.Relation, now time.Time) string {
	t := store.ParseTS(r.UpdatedAtCompat())
	if t.IsZero() {
		return "unknown"
	}
	d := now.Sub(t)
	if d < 24*time.Hour {
		return "today"
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// upcomingCalendar returns calendar events via the device bridge (1h window
// is approximated by the bridge list; empty on any failure — honest).
func (s *Server) upcomingCalendar(ctx context.Context, hours int) ([]map[string]any, error) {
	if s.Agent == nil || s.Agent.Tools.DeviceBridgeFn == nil {
		return nil, fmt.Errorf("device bridge unavailable")
	}
	out, err := s.Agent.Tools.DeviceBridgeFn(ctx, "calendar.list", map[string]any{"days": 1})
	if err != nil {
		return nil, err
	}
	raw, _ := out["events"].([]any)
	var evs []map[string]any
	now := time.Now()
	for _, v := range raw {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		startMs, _ := m["start_ms"].(float64)
		start := time.Unix(int64(startMs)/1000, 0)
		if start.After(now) && start.Before(now.Add(time.Duration(hours)*time.Hour)) {
			m["start"] = start.Format("Mon 15:04")
			evs = append(evs, m)
		}
	}
	return evs, nil
}

// --- HTTP surface ----------------------------------------------------------

// GET  /api/v1/proactive            → {settings, journal, interrupts_today}
// POST /api/v1/proactive            {level?, max_interrupt_per_day?}
// POST /api/v1/proactive/evaluate   → run one sweep now {decisions:[...]}
// POST /api/v1/proactive/mute       {reason}
func (s *Server) proactiveHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/proactive"), "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		settings := s.DB.GetProactiveSettings()
		journal := s.DB.RecentProactiveDecisions(50)
		today, _ := s.DB.ProactiveInterruptsToday()
		writeJSON(w, 200, map[string]any{
			"settings": settings, "journal": journal,
			"interrupts_today": today, "levels": []string{"silent", "digest", "proactive"},
		})
	case rest == "" && r.Method == http.MethodPost:
		var body struct {
			Level        *string `json:"level,omitempty"`
			MaxInterrupt *int    `json:"max_interrupt_per_day,omitempty"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		settings := s.DB.GetProactiveSettings()
		if body.Level != nil {
			lv := strings.ToLower(strings.TrimSpace(*body.Level))
			if lv != "silent" && lv != "digest" && lv != "proactive" {
				writeErr(w, 400, "bad_level", "level must be silent|digest|proactive")
				return
			}
			settings.Level = lv
		}
		if body.MaxInterrupt != nil {
			settings.MaxInterrupt = *body.MaxInterrupt
		}
		if err := s.DB.SetProactiveSettings(settings); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("proactive_settings_set", map[string]any{"level": settings.Level, "max_interrupt": settings.MaxInterrupt})
		writeJSON(w, 200, map[string]any{"settings": s.DB.GetProactiveSettings()})
	case rest == "evaluate" && r.Method == http.MethodPost:
		decisions := s.evaluateProactive(r.Context())
		writeJSON(w, 200, map[string]any{"decisions": decisions, "count": len(decisions)})
	case rest == "mute" && r.Method == http.MethodPost:
		var body struct {
			Reason string `json:"reason"`
		}
		if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Reason) == "" {
			writeErr(w, 400, "bad_request", "reason required")
			return
		}
		if err := s.DB.MuteProactiveReason(body.Reason); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("proactive_reason_muted", map[string]any{"reason": body.Reason})
		writeJSON(w, 200, map[string]any{"ok": true, "settings": s.DB.GetProactiveSettings()})
	default:
		writeErr(w, 404, "not_found", "unknown proactive route")
	}
}
