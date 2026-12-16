package api

// v4 agent kernel wiring: invoke_model (cross-model calls through the
// router), delegate_task (isolated child runs with budgets/depth/scope),
// and schedule_create (jobs/automations from runs). All routing honours
// the v3.9 thermal restriction (RoleHeavy excluded >85 °C) and the
// provider health ledger; nothing here bypasses ProvidersFor.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cognos/internal/agent"
	"cognos/internal/infer"
	"cognos/internal/store"
)

// pickProviders resolves (role, providerName, model) to ordered providers.
func (s *Server) pickProviders(role, providerName string) []store.Provider {
	var rl infer.Role
	switch role {
	case "heavy":
		rl = infer.RoleHeavy
	case "consolidation":
		rl = infer.RoleConsolidation
	case "embedding":
		rl = infer.RoleEmbedding
	default:
		rl = infer.RoleChat
	}
	all := s.Router.ProvidersFor(rl)
	if providerName != "" {
		var filtered []store.Provider
		for _, p := range all {
			if strings.EqualFold(p.Name, providerName) {
				filtered = append(filtered, p)
			}
		}
		if len(filtered) > 0 {
			return filtered
		}
		return nil // explicit provider requested but unavailable — honest empty
	}
	return all
}

// invokeModelCall executes one cross-model call and returns reply + est tokens.
func (s *Server) invokeModelCall(ctx context.Context, role, providerName, model, prompt, system string) (string, int, error) {
	providers := s.pickProviders(role, providerName)
	if len(providers) == 0 {
		if role == "heavy" {
			return "", 0, fmt.Errorf("no provider available for role %q (none configured, or heavy thermally restricted >85°C)", role)
		}
		return "", 0, fmt.Errorf("no provider available for role %q", role)
	}
	p := providers[0]
	msgs := []infer.Message{}
	if system != "" {
		msgs = append(msgs, infer.Message{Role: "system", Content: system})
	}
	msgs = append(msgs, infer.Message{Role: "user", Content: prompt})
	reply, usage, err := infer.ChatOnceUsage(ctx, p, model, msgs)
	if err != nil {
		s.Router.RecordOutcome(p, 0, nil, err)
		return "", 0, err
	}
	s.Router.RecordOutcome(p, 0, usage, nil)
	tok := 0
	if usage != nil {
		tok = usage.TotalTokens
	}
	if tok == 0 {
		tok = (len(prompt) + len(reply)) / 4
	}
	return reply, tok, nil
}

// delegateRun spawns an isolated child run and waits for its result contract.
func (s *Server) delegateRun(ctx context.Context, parentID, goal, contextText, role, model string, timeoutS int, allowNested bool, budget int, allowTools []string, parentDepth int) (string, error) {
	if s.Agent == nil {
		return "", fmt.Errorf("agent engine unavailable")
	}
	allowed := map[string]bool{}
	for _, t := range allowTools {
		allowed[t] = true
	}
	// Children inherit approval posture conservatively: a child never
	// silently pre-approves sensitive work the parent gated. PreApproved
	// (automation/skill parents) propagates; otherwise the child plans
	// without a gate but its tool scope is the real control (documented).
	eng := s.Agent
	childGoal := goal
	if contextText != "" {
		childGoal = goal + "\n\nContext from parent:\n" + contextText
	}
	run := eng.StartChild(parentID, childGoal, role, model, time.Duration(timeoutS)*time.Second, budget, allowed, parentDepth)
	select {
	case <-run.Done:
	case <-ctx.Done():
		_ = eng.Cancel(run.ID)
		return "", fmt.Errorf("delegate_task cancelled by parent context")
	case <-time.After(time.Duration(timeoutS)*time.Second + 15*time.Second):
		_ = eng.Cancel(run.ID)
		return "", fmt.Errorf("delegate_task timed out after %ds (child %s cancelled)", timeoutS, run.ID)
	}
	snap := run.Snapshot()
	summary, evidence := run.ChildResult()
	contract := map[string]any{
		"status":        snap["status"],
		"child_run_id":  run.ID,
		"role":          role,
		"depth":         parentDepth + 1,
		"summary":       summary,
		"evidence":      evidence,
		"files_touched": touchedFiles(run),
		"usage":         map[string]any{"tokens_used_est": snap["tokens_used_est"], "token_budget": snap["token_budget"]},
	}
	if errStr, _ := snap["error"].(string); errStr != "" {
		contract["error"] = errStr
	}
	b, _ := json.Marshal(contract)
	return string(b), nil
}

func touchedFiles(r *agent.Run) []string {
	var out []string
	seen := map[string]bool{}
	for _, st := range r.Steps {
		if st.Tool == "file_write" || st.Tool == "memory_write" || st.Tool == "graph_upsert" {
			if p, ok := st.Args["path"].(string); ok && p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
			if p, ok := st.Args["subject"].(string); ok && p != "" {
				key := "fact:" + p
				if !seen[key] {
					seen[key] = true
					out = append(out, key)
				}
			}
		}
	}
	return out
}

// scheduleFromRun creates a job (interval/cron) or automation from a run.
func (s *Server) scheduleFromRun(ctx context.Context, name, kind, expr, action, payload string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("name required")
	}
	if kind == "" {
		kind = "interval"
	}
	if payload == "" {
		payload = "{}"
	}
	switch kind {
	case "interval", "cron", "daily", "once":
		j := store.Job{Name: name, ScheduleKind: kind, ScheduleExpr: expr, Action: action, Enabled: true}
		if _, err := s.DB.UpsertJob(j); err != nil {
			return "", err
		}
		return fmt.Sprintf("job %q created (kind=%s expr=%q action=%s)", name, kind, expr, action), nil
	case "automation":
		var p map[string]any
		_ = json.Unmarshal([]byte(payload), &p)
		if p == nil {
			p = map[string]any{}
		}
		triggerKind, _ := p["trigger_kind"].(string)
		if triggerKind == "" {
			triggerKind = "interval"
		}
		id, err := s.DB.UpsertAutomation(store.Automation{
			Name: name, TriggerKind: triggerKind, TriggerExpr: expr,
			Action: action, ActionPayload: payload, Enabled: true,
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("automation %q created (id=%d, trigger=%s %q, action=%s)", name, id, triggerKind, expr, action), nil
	default:
		return "", fmt.Errorf("unknown schedule kind %q (interval|cron|daily|once|automation)", kind)
	}
}
