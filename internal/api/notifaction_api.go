// Actionable inbox (v3.5): one-tap actions on cognos + device
// notifications. Every action returns the concrete artifact it created
// (job id, fire time, event id) or an honest error - never fake success.
package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type notifActionReq struct {
	Kind    string `json:"kind"` // notification|device_notification
	ID      int64  `json:"id"`
	Action  string `json:"action"` // done|snooze|task|note|calendar|mute_app|dismiss
	Minutes int    `json:"minutes,omitempty"`
	Days    int    `json:"days,omitempty"`
}

func (s *Server) loadNotif(kind string, id int64) (title, body, pkg string, ok bool) {
	switch kind {
	case "device_notification":
		devs, _ := s.DB.ListDeviceNotifications(200)
		for _, n := range devs {
			if n.ID == id {
				return n.Title, n.Text, n.Pkg, true
			}
		}
		return "", "", "", false
	default: // notification
		ns, _ := s.DB.ListNotifications(200, false)
		for _, n := range ns {
			if n.ID == id {
				return n.Title, n.Body, "cognos", true
			}
		}
		return "", "", "", false
	}
}

func (s *Server) markNotif(kind string, id int64, read, handled bool) {
	if kind == "device_notification" {
		_ = s.DB.SetDeviceNotifState(id, read, handled)
	} else if read {
		_ = s.DB.MarkNotificationRead(id)
	}
}

// notifAction POST /api/v1/notifications/action
func (s *Server) notifAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var req notifActionReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "notification"
	}
	if req.ID <= 0 {
		writeErr(w, 400, "bad_id", "id required")
		return
	}
	title, body, pkg, ok := s.loadNotif(kind, req.ID)
	if !ok {
		writeErr(w, 404, "not_found", "notification not found")
		return
	}
	text := strings.TrimSpace(title + " " + body)
	result := map[string]any{"ok": true, "kind": kind, "id": req.ID, "action": req.Action}

	switch req.Action {
	case "important", "unimportant":
		var ruleKey string
		if kind == "device_notification" {
			ruleKey = "pkg:" + pkg
		} else {
			ruleKey = "inbox:info"
			if ns, err := s.DB.ListNotifications(200, false); err == nil {
				for _, n := range ns {
					if n.ID == req.ID {
						k := n.Kind
						if k == "" {
							k = "info"
						}
						ruleKey = "inbox:" + k
						break
					}
				}
			}
		}
		r, err := s.saveSignalRule(ruleKey, req.Action == "important")
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		result["rule"] = r
		if req.Action == "important" {
			result["message"] = "similar items from " + ruleKey + " will rank higher"
		} else {
			result["message"] = "similar items from " + ruleKey + " will rank lower"
		}
	case "done", "dismiss":
		s.markNotif(kind, req.ID, true, true)
		result["message"] = "handled"
	case "snooze":
		mins := req.Minutes
		if mins <= 0 {
			mins = 60
		}
		fireAt := time.Now().Add(time.Duration(mins) * time.Minute)
		pt := ParsedTask{
			Kind: "reminder", Name: taskName("snooze", text), Title: capText(text, 90),
			FireAt: fireAt.Format(time.RFC3339), Action: "notify",
			Payload: map[string]any{"title": "⏰ " + capText(text, 90), "body": capText(text, 200), "kind": "snooze"},
		}
		id, err := s.persistTask(pt)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.markNotif(kind, req.ID, true, true)
		result["job_id"] = id
		result["fire_at"] = pt.FireAt
		result["message"] = "snoozed until " + fireAt.Format("Mon 15:04")
	case "task":
		// Try the one-sentence parser first; fall back to a notify job.
		sentence := "remind me in 1 hours to " + capText(text, 120)
		if req.Minutes > 0 {
			sentence = fmt.Sprintf("in %d minutes ping me to %s", req.Minutes, capText(text, 120))
		}
		pt, perr := ParseTaskText(sentence, time.Now())
		if perr != nil {
			pt = ParsedTask{
				Kind: "reminder", Name: taskName("task", text), Title: capText(text, 90),
				FireAt: time.Now().Add(time.Hour).Format(time.RFC3339), Action: "notify",
				Payload: map[string]any{"title": "⏰ " + capText(text, 90), "body": capText(text, 200), "kind": "task"},
			}
		}
		id, err := s.persistTask(pt)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		result["job_id"] = id
		result["message"] = "task created: " + pt.Title
	case "note":
		n, err := s.ingestText("note: "+capText(title, 80), "inbox-note", body)
		if err != nil {
			writeErr(w, 500, "ingest_error", err.Error())
			return
		}
		s.markNotif(kind, req.ID, true, true)
		result["chunks"] = n
		result["message"] = fmt.Sprintf("saved to memory (%d chunks)", n)
	case "calendar":
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		out, err := s.callBridge(ctx, "calendar.create", map[string]any{
			"title": capText(text, 120), "start_ms": time.Now().UnixMilli(), "end_ms": time.Now().Add(time.Hour).UnixMilli(),
		})
		cancel()
		if err != nil {
			writeJSON(w, 502, map[string]any{"ok": false, "error": "bridge unreachable - calendar event NOT created: " + err.Error()})
			return
		}
		result["event"] = out
		result["message"] = "calendar event created"
	case "mute_app":
		if kind != "device_notification" {
			writeErr(w, 400, "bad_kind", "mute_app applies to device notifications only")
			return
		}
		mutes := append(s.DB.MutedPackages(), pkg)
		stored, err := s.DB.SetMutedPackages(mutes)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.markNotif(kind, req.ID, true, true)
		result["muted_packages"] = stored
		result["message"] = "muted " + pkg
	default:
		writeErr(w, 400, "bad_action", "action must be done|snooze|task|note|calendar|mute_app|dismiss|important|unimportant")
		return
	}

	s.audit("notification_action", map[string]any{"kind": kind, "id": req.ID, "action": req.Action})
	writeJSON(w, 200, result)
}
