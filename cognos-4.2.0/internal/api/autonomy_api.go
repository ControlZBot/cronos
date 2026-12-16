// v3 autonomy surface: automation rules, notification inbox, persistent
// agent runs + skills + tools, audit log. Host impl for internal/automation.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cognos/internal/agent"
	"cognos/internal/automation"
	"cognos/internal/device"
	"cognos/internal/ingest"
	"cognos/internal/store"
)

// ---------- Host ----------

type autoHost struct{ s *Server }

func (h *autoHost) RunAgentGoal(ctx context.Context, goal, source string) (string, error) {
	run := h.s.Agent.StartOpts(goal, source, agent.StartOptions{PreApproved: true})
	return run.ID, nil
}

func (h *autoHost) RunShell(ctx context.Context, cmd string) (string, error) {
	return automation.ShellRunner(ctx, cmd)
}

func (h *autoHost) IngestURL(ctx context.Context, url string) (int, error) {
	return ingest.IngestURL(ctx, h.s.DB, url, h.s.embedder())
}

func (h *autoHost) Consolidate(ctx context.Context) error {
	sessions, err := h.s.DB.ListSessions(200)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		_, _ = h.s.Mem.ConsolidateSession(ctx, sess.ID)
	}
	return nil
}

func (h *autoHost) DecayPass(ctx context.Context) error {
	_, err := h.s.DB.DecayPass()
	return err
}

func (h *autoHost) ReembedPass(ctx context.Context) error { return h.s.reembedPass(ctx) }

func (h *autoHost) WatchSweep(ctx context.Context) (int, error) {
	return h.s.sweepAllWatches(ctx)
}

func (h *autoHost) Telemetry(ctx context.Context) device.TelemetrySnapshot {
	return h.s.Device.Snapshot(ctx, h.s.Cfg.DataDir)
}

func (h *autoHost) Notify(title, body, kind string) { h.s.notify(title, body, kind) }

// ---------- server helpers ----------

// notify records an inbox entry, pushes (ntfy/webhook when configured), and
// broadcasts over /ws/events. Failures are logged, never swallowed silently.
func (s *Server) notify(title, body, kind string) {
	id, err := s.DB.AddNotification(title, body, kind)
	if err != nil {
		log.Printf("notify: inbox write failed: %v", err)
		return
	}
	// v3.7: proactive nudge on new inbox items (deduped, cheap).
	go s.maybeNudgeForTrigger(nudgeTrigger{Kind: "notification", ID: id, Title: title, Text: body})
	push := automation.Push(context.Background(), s.DB, title, body, kind)
	s.broadcast(agent.Event{Kind: "notification", RunID: fmt.Sprintf("%d", id), Status: kind, JobID: title, Error: body, At: time.Now()})
	if push != "" {
		log.Printf("notify #%d push: %s", id, push)
	}
}

// audit appends an audit row (errors logged, not fatal to the request).
func (s *Server) audit(action string, detail map[string]any) {
	if err := s.DB.Audit("ui", action, detail); err != nil {
		log.Printf("audit %s failed: %v", action, err)
	}
}

// fireAutoEvent dispatches a domain event to automation rules (async-safe).
func (s *Server) fireAutoEvent(ev automation.Event) {
	if s.Auto == nil {
		return
	}
	go s.Auto.FireEvent(context.Background(), ev)
}

// StartAutomationLoops runs the automation tick loop + startup rules. Called
// from main after the server is listening (idempotent guard inside).
func (s *Server) StartAutomationLoops() {
	if s.Auto == nil {
		return
	}
	go func() {
		s.Auto.FireStartup(context.Background())
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for range t.C {
			s.Auto.Tick(context.Background())
		}
	}()
}

// ---------- automations ----------

func (s *Server) automations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		rows, err := s.DB.ListAutomations()
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		writeJSON(w, 200, rows)
	case "POST":
		var body struct {
			Name          string          `json:"name"`
			TriggerKind   string          `json:"trigger_kind"`
			TriggerExpr   string          `json:"trigger_expr"`
			Action        string          `json:"action"`
			ActionPayload json.RawMessage `json:"action_payload"`
			Enabled       *bool           `json:"enabled"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		if strings.TrimSpace(body.Name) == "" {
			writeErr(w, 400, "missing_name", "name required")
			return
		}
		if body.TriggerKind == "" {
			body.TriggerKind = "interval"
		}
		if body.Action == "" {
			writeErr(w, 400, "missing_action", "action required (agent_goal|shell|notify|ingest_url|consolidate|decay_pass|webhook|reembed_pass)")
			return
		}
		payload := "{}"
		if len(body.ActionPayload) > 0 {
			payload = string(body.ActionPayload)
		}
		enabled := true
		if body.Enabled != nil {
			enabled = *body.Enabled
		}
		id, err := s.DB.UpsertAutomation(store.Automation{
			Name: body.Name, TriggerKind: body.TriggerKind, TriggerExpr: body.TriggerExpr,
			Action: body.Action, ActionPayload: payload, Enabled: enabled,
		})
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("automation_upsert", map[string]any{"id": id, "name": body.Name, "trigger": body.TriggerKind, "action": body.Action})
		writeJSON(w, 201, map[string]any{"id": id, "name": body.Name})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

func (s *Server) automationItem(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// /api/v1/automations/{id}[/fires]
	if len(parts) < 4 {
		writeErr(w, 404, "not_found", "automation id required")
		return
	}
	id, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "automation id must be numeric")
		return
	}
	action := ""
	if len(parts) >= 5 {
		action = parts[4]
	}
	switch {
	case r.Method == "DELETE":
		if err := s.DB.DeleteAutomation(id); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("automation_delete", map[string]any{"id": id})
		writeJSON(w, 200, map[string]any{"deleted": true})
	case r.Method == "GET" && action == "fires":
		rows, err := s.DB.ListAutomationFires(id, 30)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		writeJSON(w, 200, rows)
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// ---------- notifications ----------

func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		unreadOnly := r.URL.Query().Get("unread") == "1"
		rows, err := s.DB.ListNotifications(50, unreadOnly)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		count, _ := s.DB.UnreadNotificationCount()
		writeJSON(w, 200, map[string]any{"notifications": rows, "unread": count})
	case "POST":
		var body struct {
			ID int64 `json:"id"`
		}
		_ = decodeJSON(r, &body)
		if err := s.DB.MarkNotificationRead(body.ID); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// ---------- persistent runs + skills + tools ----------

func (s *Server) agentRunsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	rows, err := s.DB.ListAgentRuns(50)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"runs": rows})
}

func (s *Server) skills(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		rows, err := s.DB.ListSkills()
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		writeJSON(w, 200, rows)
	case "DELETE":
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) < 4 {
			writeErr(w, 400, "bad_id", "skill id required")
			return
		}
		id, err := strconv.ParseInt(parts[3], 10, 64)
		if err != nil {
			writeErr(w, 400, "bad_id", "skill id must be numeric")
			return
		}
		if err := s.DB.DeleteSkill(id); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"deleted": true})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

func (s *Server) skillRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 5 {
		writeErr(w, 404, "not_found", "skill id required")
		return
	}
	id, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "skill id must be numeric")
		return
	}
	skills, err := s.DB.ListSkills()
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	for _, sk := range skills {
		if sk.ID == id {
			run := s.Agent.StartSource(sk.Goal, "skill")
			go func(runID string, skID int64) {
				if run, ok := s.Agent.Get(runID); ok {
					<-run.Done
					_ = s.DB.RecordSkillUse(skID, run.Status == "done")
				}
			}(run.ID, sk.ID)
			writeJSON(w, 201, map[string]any{"run_id": run.ID, "skill": sk.Name})
			return
		}
	}
	writeErr(w, 404, "not_found", "skill not found")
}

func (s *Server) toolsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	writeJSON(w, 200, map[string]any{"tools": s.Agent.Tools.ListTools()})
}

func (s *Server) toolsReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	loaded, errs := s.Agent.Tools.LoadCustomTools()
	s.audit("tools_reload", map[string]any{"loaded": loaded, "errors": errs})
	writeJSON(w, 200, map[string]any{"loaded": loaded, "errors": errs})
}

func (s *Server) toolsRegistry(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	// v4: forged-tool registry with approval state (hash identity).
	type row struct {
		Name         string   `json:"name"`
		Description  string   `json:"description"`
		Runtime      string   `json:"runtime"`
		Permissions  []string `json:"permissions"`
		Hash         string   `json:"hash"`
		Approved     bool     `json:"approved"`
		ApprovedHash string   `json:"approved_hash,omitempty"`
		Tests        int      `json:"tests"`
	}
	out := []row{}
	for _, ct := range s.Agent.Tools.CustomTools() {
		// Always recompute (v4.1 sweep): a cached hash would show stale
		// approval after an on-disk edit.
		h := agent.DirContentHash(ct.Dir, ct.Manifest)
		out = append(out, row{
			Name: ct.Manifest.Name, Description: ct.Manifest.Description,
			Runtime: ct.Manifest.Runtime, Permissions: ct.Manifest.Permissions,
			Hash: h, Approved: s.Agent.Tools.IsApproved(ct.Manifest.Name, h),
			ApprovedHash: s.Agent.Tools.ApprovedHash(ct.Manifest.Name),
			Tests:        len(ct.Manifest.Tests),
		})
	}
	writeJSON(w, 200, map[string]any{"custom_tools": out})
}

func (s *Server) toolItem(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeErr(w, 404, "not_found", "tool name required")
		return
	}
	name := parts[3]
	// v4 sub-actions: /api/v1/tools/{name}/approve|revoke|test
	if len(parts) >= 5 {
		switch parts[4] {
		case "approve", "revoke":
			if r.Method != "POST" {
				writeErr(w, 405, "method_not_allowed", r.Method)
				return
			}
			ct, ok := s.Agent.Tools.LookupCustom(name)
			if !ok {
				writeErr(w, 404, "not_found", "custom tool not found")
				return
			}
			h := agent.DirContentHash(ct.Dir, ct.Manifest)
			approve := parts[4] == "approve"
			s.Agent.Tools.SetApproved(name, h, approve)
			s.audit("tool_approve", map[string]any{"name": name, "hash": h, "approved": approve})
			writeJSON(w, 200, map[string]any{"ok": true, "name": name, "hash": h, "approved": approve})
			return
		case "test":
			if r.Method != "POST" {
				writeErr(w, 405, "method_not_allowed", r.Method)
				return
			}
			res, err := s.Agent.Tools.Run(r.Context(), "tool_test", map[string]any{"name": name})
			if err != nil {
				writeErr(w, 400, "test_failed", err.Error())
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "output": res.Output})
			return
		}
	}
	if r.Method != "DELETE" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	s.Agent.Tools.UnregisterCustom(name)
	// v4: actually remove the tool directory (was unregister-only).
	dir := filepath.Join(s.Agent.Tools.ToolsDir(), name)
	removed := false
	if err := os.RemoveAll(dir); err == nil {
		removed = true
	}
	s.audit("tool_unregister", map[string]any{"name": name, "dir_removed": removed})
	writeJSON(w, 200, map[string]any{"unregistered": true, "dir_removed": removed, "name": name})
}

// ---------- audit ----------

func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	rows, err := s.DB.ListAudit(100)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, rows)
}

// registerBuiltinSkills registers DB skills as callable agent tools.
// Called at boot; new skills auto-saved by the engine register on Tools
// reload and on skill run.
func registerBuiltinSkills(s *Server) {
	skills, err := s.DB.ListSkills()
	if err != nil {
		return
	}
	for _, sk := range skills {
		sk := sk
		name := "skill_" + sk.Name
		s.Agent.Tools.RegisterSkill(name, func(ctx context.Context, args map[string]any) (agent.Result, error) {
			run := s.Agent.StartSource(sk.Goal, "skill")
			return agent.Result{Output: fmt.Sprintf("skill %q started as run %s (goal: %s)", sk.Name, run.ID, sk.Goal)}, nil
		})
	}
}
