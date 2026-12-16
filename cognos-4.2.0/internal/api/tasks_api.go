// One-sentence tasks (v3.2): plain-language → real scheduled rows.
//
// ParseTaskText is a zero-LLM heuristic (works in sentinel, works offline):
//   - "remind me tomorrow at 9 to …" / "in 20 minutes ping me …" → job (notify)
//   - "when I plug in tonight, back up + re-embed" → charging task
//   - "ping me if the visa thing changes" → event watcher automation
//
// Anything unparseable returns an honest error with examples — never a guess.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cognos/internal/store"
)

// ParsedTask is the preview/created representation shared by parse+create.
type ParsedTask struct {
	Kind        string `json:"kind"` // reminder|charging|watcher
	Name        string `json:"name"`
	Title       string `json:"title"`
	FireAt      string `json:"fire_at,omitempty"` // reminder (RFC3339)
	Action      string `json:"action"`
	Payload     any    `json:"payload"`
	Event       string `json:"event,omitempty"` // watcher trigger_expr
	Description string `json:"description"`
}

var (
	reInMinutes = regexp.MustCompile(`(?i)^in (\d+)\s*(m|min|mins|minutes?|h|hour|hours?)\b`)
	reAtTime    = regexp.MustCompile(`(?i)\bat (\d{1,2})(?::(\d{2}))?\s*(am|pm)?\b`)
	reAfterVerb = regexp.MustCompile(`(?i)\b(remind( me)?|ping( me)?|notify( me)?)\b`)
)

// ParseTaskText parses one sentence into a task. now is injected for tests.
func ParseTaskText(text string, now time.Time) (ParsedTask, error) {
	raw := strings.TrimSpace(text)
	lower := strings.ToLower(raw)
	if raw == "" {
		return ParsedTask{}, fmt.Errorf("empty task")
	}

	// 1) Charging tasks: "when i plug in …" / "when plugged in …" / "on charge …"
	if strings.Contains(lower, "plug in") || strings.Contains(lower, "plugged in") ||
		strings.Contains(lower, "on charge") || strings.Contains(lower, "when charging") {
		action, payload, title := chargingFromText(raw)
		return ParsedTask{
			Kind: "charging", Name: taskName("charge", title), Title: title,
			Action: action, Payload: payload,
			Description: "Runs when you plug in (eco catch-up).",
		}, nil
	}

	// 2) Watchers: "ping me if … changes/arrives/happens" (no time given)
	if strings.HasPrefix(lower, "ping me if") || strings.HasPrefix(lower, "notify me if") ||
		strings.HasPrefix(lower, "tell me if") || strings.Contains(lower, " if ") && !reInMinutes.MatchString(lower) && !strings.Contains(lower, "at ") {
		topic := watcherTopic(raw)
		event := "ingest_done"
		if strings.Contains(lower, "notification") || strings.Contains(lower, "agent") {
			event = "notify_sent"
		}
		if strings.Contains(lower, "run") && strings.Contains(lower, "finish") {
			event = "run_done"
		}
		title := "Watch: " + topic
		return ParsedTask{
			Kind: "watcher", Name: taskName("watch", topic), Title: title,
			Action: "notify", Payload: map[string]any{"title": "cognos watcher", "body": topic, "kind": "watcher"},
			Event:       event,
			Description: "Fires when related activity is ingested/observed (best-effort honest limits).",
		}, nil
	}

	// 3) Reminders with relative time: "in 20 minutes ping me to …"
	if m := reInMinutes.FindStringSubmatch(lower); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := strings.ToLower(m[2])
		d := time.Duration(n) * time.Minute
		if strings.HasPrefix(unit, "h") {
			d = time.Duration(n) * time.Hour
		}
		at := now.Add(d)
		title := reminderTitle(raw)
		return ParsedTask{
			Kind: "reminder", Name: taskName("remind", title), Title: title,
			FireAt: at.Format(time.RFC3339), Action: "notify",
			Payload:     map[string]any{"title": "⏰ " + title, "body": title, "kind": "reminder"},
			Description: "Fires " + at.Format("Mon 15:04") + ".",
		}, nil
	}

	// 4) Reminders with a clock time: "remind me tomorrow at 9 to …", "at 18:30 ping me …"
	if m := reAtTime.FindStringSubmatch(lower); m != nil && reAfterVerb.MatchString(lower) {
		at, ok := clockTimeFromMatch(m, now)
		if ok {
			title := reminderTitle(raw)
			return ParsedTask{
				Kind: "reminder", Name: taskName("remind", title), Title: title,
				FireAt: at.Format(time.RFC3339), Action: "notify",
				Payload:     map[string]any{"title": "⏰ " + title, "body": title, "kind": "reminder"},
				Description: "Fires " + at.Format("Mon 2 Jan 15:04") + ".",
			}, nil
		}
	}

	return ParsedTask{}, fmt.Errorf(`couldn't understand that task. Try: "remind me tomorrow at 9 to call Ali", "in 20 minutes ping me to stretch", "when I plug in tonight, back up and re-embed", or "ping me if the visa thing changes"`)
}

func clockTimeFromMatch(m []string, now time.Time) (time.Time, bool) {
	h, err1 := strconv.Atoi(m[1])
	min := 0
	if m[2] != "" {
		min, _ = strconv.Atoi(m[2])
	}
	ap := strings.ToLower(m[3])
	if ap == "pm" && h < 12 {
		h += 12
	}
	if ap == "am" && h == 12 {
		h = 0
	}
	if err1 != nil || h < 0 || h > 23 || min < 0 || min > 59 {
		return time.Time{}, false
	}
	at := time.Date(now.Year(), now.Month(), now.Day(), h, min, 0, 0, now.Location())
	if !at.After(now) {
		at = at.Add(24 * time.Hour)
	}
	return at, true
}

// reminderTitle extracts the "what" from a reminder sentence.
func reminderTitle(raw string) string {
	s := raw
	// strip leading "in N minutes/hours"
	s = reInMinutes.ReplaceAllString(s, "")
	// strip "at H(:MM)? (am|pm)?"
	s = reAtTime.ReplaceAllString(s, "")
	// strip verbs
	s = reAfterVerb.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "to ")
	s = strings.TrimPrefix(s, ":")
	s = strings.TrimSpace(strings.TrimSuffix(s, "?"))
	if s == "" {
		return "Reminder"
	}
	// capitalize first letter (keep it friendly, not shouty)
	r := []rune(s)
	r[0] = []rune(strings.ToUpper(string(r[0])))[0]
	s = string(r)
	if len([]rune(s)) > 90 {
		s = string([]rune(s)[:90])
	}
	return s
}

func watcherTopic(raw string) string {
	lower := strings.ToLower(raw)
	for _, pfx := range []string{"ping me if ", "notify me if ", "tell me if "} {
		if strings.HasPrefix(lower, pfx) {
			t := strings.TrimSpace(raw[len(pfx):])
			t = strings.TrimSuffix(t, " changes")
			t = strings.TrimSuffix(t, " change")
			t = strings.TrimSuffix(t, "?")
			if t != "" {
				return t
			}
		}
	}
	return strings.TrimSpace(raw)
}

// chargingFromText maps plug-in sentences to existing actions.
func chargingFromText(raw string) (action string, payload any, title string) {
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "back up") || strings.Contains(lower, "backup"):
		return "backup", map[string]any{"note": raw}, "Backup when plugged in"
	case strings.Contains(lower, "re-embed") || strings.Contains(lower, "reembed"):
		return "reembed_pass", map[string]any{"note": raw}, "Re-embed when plugged in"
	case strings.Contains(lower, "consolidat"):
		return "consolidate", map[string]any{"note": raw}, "Consolidate memory when plugged in"
	case strings.Contains(lower, "decay"):
		return "decay_pass", map[string]any{"note": raw}, "Decay pass when plugged in"
	default:
		// generic: consolidate (always useful, always safe)
		return "consolidate", map[string]any{"note": raw}, "Memory upkeep when plugged in"
	}
}

func taskName(prefix, title string) string {
	slug := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r == ' ' || r == '-' || r == '_':
			return '-'
		default:
			return -1
		}
	}, strings.ToLower(title))
	slug = strings.Trim(slug, "-")
	if len(slug) > 48 {
		slug = slug[:48]
	}
	if slug == "" {
		slug = "task"
	}
	return prefix + "-" + slug
}

// --- handlers ---

type taskReq struct {
	Text string `json:"text"`
}

// tasksParse: POST {text} → ParsedTask preview (no writes).
func (s *Server) tasksParse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body taskReq
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	pt, err := ParseTaskText(body.Text, time.Now())
	if err != nil {
		writeErr(w, 400, "unparseable", err.Error())
		return
	}
	writeJSON(w, 200, pt)
}

// tasksCreate: POST {text} → parse + persist (job / charging task / automation).
func (s *Server) tasksCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body taskReq
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	pt, err := ParseTaskText(body.Text, time.Now())
	if err != nil {
		writeErr(w, 400, "unparseable", err.Error())
		return
	}
	id, err := s.persistTask(pt)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("task_created", map[string]any{"kind": pt.Kind, "name": pt.Name, "id": id})
	writeJSON(w, 200, map[string]any{"ok": true, "id": id, "task": pt})
}

// tasksList: GET → created tasks preview (jobs + charging + watchers).
func (s *Server) tasksList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	out := map[string]any{
		"charging_tasks": mustList(s.DB.ListChargingTasks(20)),
		"jobs":           mustList(s.DB.ListJobs()),
		"watchers":       watcherPreviews(s.DB),
	}
	writeJSON(w, 200, out)
}

func mustList[T any](v []T, err error) []T {
	if err != nil {
		return nil
	}
	return v
}

func watcherPreviews(db *store.DB) []store.Automation {
	autos, err := db.ListAutomations()
	if err != nil {
		return nil
	}
	var out []store.Automation
	for _, a := range autos {
		if a.TriggerKind == "event" {
			out = append(out, a)
		}
	}
	return out
}

// persistTask writes the row for a parsed task. Returns the row id.
func (s *Server) persistTask(pt ParsedTask) (int64, error) {
	payloadJSON, _ := json.Marshal(pt.Payload)
	switch pt.Kind {
	case "reminder":
		at, _ := time.Parse(time.RFC3339, pt.FireAt)
		return s.DB.CreateJob(store.Job{
			Name: pt.Name, ScheduleKind: "once", ScheduleExpr: pt.FireAt,
			Action: "notify", Enabled: true, NextRunAt: at,
		})
	case "charging":
		return s.DB.UpsertChargingTask(store.ChargingTask{
			Name: pt.Name, Action: pt.Action, Payload: string(payloadJSON),
		})
	case "watcher":
		return s.DB.UpsertAutomation(store.Automation{
			Name: pt.Name, TriggerKind: "event", TriggerExpr: pt.Event,
			Action: pt.Action, ActionPayload: string(payloadJSON), Enabled: true,
		})
	default:
		return 0, fmt.Errorf("unknown task kind %q", pt.Kind)
	}
}

// runChargingTasks executes pending plug-in tasks (eco catch-up hook).
// Actions reuse scheduler action names where they exist (consolidate,
// reembed_pass, decay_pass, backup) so behavior is identical to jobs.
func (s *Server) runChargingTasks(ctx context.Context) {
	tasks, err := s.DB.PendingChargingTasks(20)
	if err != nil || len(tasks) == 0 {
		return
	}
	for _, t := range tasks {
		status, errStr := "done", ""
		if fn, ok := s.Scheduler.Actions[t.Action]; ok {
			if err := fn(ctx); err != nil {
				status, errStr = "error", err.Error()
			}
		} else if t.Action == "backup" {
			// Backup is an HTTP-layer op; queue a memory note instead of
			// faking it — honest failure recorded on the row.
			status, errStr = "error", "backup action runs via Vault → Backup; queued note only"
			s.notify("Charging task pending", "Backup requested: open Vault → Backup to run it (or POST /api/v1/backup).", "info")
		} else {
			status, errStr = "error", "unknown charging action "+t.Action
		}
		_ = s.DB.MarkChargingTask(t.ID, status, errStr)
		s.audit("charging_task_ran", map[string]any{"name": t.Name, "action": t.Action, "status": status})
	}
}
