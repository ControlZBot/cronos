package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"cognos/internal/agent"
	"cognos/internal/store"
)

// ---------- Cronos Stage 10: skill learning lifecycle API ----------
//
// POST /api/v1/skills/distill  {run_id, name?} → sandboxed skill
// GET  /api/v1/skills/lifecycle → skills with state/hash/approved flags
// POST /api/v1/skills/{id}/promote {approved:true} → permanent (gated)
// POST /api/v1/skills/{id}/state    {state} → disabled|retired|sandbox|permanent(restore)
//
// Promotion rules: a skill may become permanent only after >=1 verified
// successful run (success_count>=1) AND explicit approval of its current
// content hash. Sandbox skills are session-scoped registrations.

func (s *Server) skillDistill(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		RunID string `json:"run_id"`
		Name  string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	if strings.TrimSpace(body.RunID) == "" {
		writeErr(w, 400, "missing_run_id", "run_id required")
		return
	}
	sk, note, err := agent.DistillRun(s.DB, body.RunID, body.Name)
	if err != nil {
		writeErr(w, 400, "distill_failed", err.Error())
		return
	}
	s.Agent.Tools.RegisterSkillSandbox(sk)
	s.audit("skill_distilled", map[string]any{"skill": sk.Name, "run_id": body.RunID, "state": sk.State})
	writeJSON(w, 200, map[string]any{"skill": sk, "note": note, "state": agent.SkillStateSandbox})
}

type skillLifecycleRow struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Goal         string   `json:"goal"`
	State        string   `json:"state"`
	SourceRunID  string   `json:"source_run_id,omitempty"`
	Capabilities []string `json:"capabilities"`
	RunCount     int      `json:"run_count"`
	SuccessCount int      `json:"success_count"`
	Approved     bool     `json:"approved"`
	Hash         string   `json:"hash"`
	StepCount    int      `json:"step_count"`
}

func (s *Server) skillsLifecycle(w http.ResponseWriter, r *http.Request) {
	skills, err := s.DB.ListSkills()
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	out := []skillLifecycleRow{}
	for _, sk := range skills {
		steps := agent.ParseSkillSteps(sk.StepsJSON)
		var caps []string
		_ = json.Unmarshal([]byte(sk.CapabilitiesJSON), &caps)
		if len(caps) == 0 {
			caps = agent.CapabilitiesOf(steps)
		}
		out = append(out, skillLifecycleRow{
			ID: sk.ID, Name: sk.Name, Goal: sk.Goal, State: skillStateOrPermanent(sk.State),
			SourceRunID: sk.SourceRunID, Capabilities: caps,
			RunCount: sk.RunCount, SuccessCount: sk.SuccessCount,
			Approved: s.Agent != nil && s.Agent.Tools.IsSkillApproved(sk),
			Hash:     agent.SkillHashOf(sk), StepCount: len(steps),
		})
	}
	writeJSON(w, 200, map[string]any{"skills": out})
}

func skillStateOrPermanent(s string) string {
	if s == "" {
		return agent.SkillStatePermanent
	}
	return s
}

func (s *Server) skillPromote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	id := skillIDFromPath(r)
	if id <= 0 {
		writeErr(w, 400, "bad_id", "skill id required")
		return
	}
	var body struct {
		Approved bool `json:"approved"`
	}
	_ = decodeJSON(r, &body)
	if !body.Approved {
		writeErr(w, 400, "approval_required", "promotion needs explicit approval (approved:true) of this skill's exact content")
		return
	}
	sk := findSkillByID(s, id)
	if sk == nil {
		writeErr(w, 404, "not_found", "skill not found")
		return
	}
	if sk.SuccessCount < 1 {
		writeErr(w, 400, "not_verified", "skill has no verified successful run yet — run it successfully first, then promote")
		return
	}
	s.Agent.Tools.ApproveSkill(*sk)
	if err := s.DB.SetSkillState(id, agent.SkillStatePermanent); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.Agent.Tools.RegisterSkillSandbox(*sk) // permanent skills also replay via the same gated path
	s.audit("skill_promoted", map[string]any{"skill": sk.Name})
	writeJSON(w, 200, map[string]any{"promoted": true, "skill": sk.Name, "state": agent.SkillStatePermanent})
}

func (s *Server) skillSetState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	id := skillIDFromPath(r)
	if id <= 0 {
		writeErr(w, 400, "bad_id", "skill id required")
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	if body.State == agent.SkillStatePermanent {
		writeErr(w, 400, "use_promote", "permanent state requires the promote endpoint (verified run + approval)")
		return
	}
	if err := s.DB.SetSkillState(id, body.State); err != nil {
		writeErr(w, 400, "bad_state", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"updated": true, "id": id, "state": body.State})
}

func skillIDFromPath(r *http.Request) int64 {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// /api/v1/skills/{id}/promote → parts: [api v1 skills {id} promote]
	for i, p := range parts {
		if p == "skills" && i+1 < len(parts) {
			if id, err := strconv.ParseInt(parts[i+1], 10, 64); err == nil {
				return id
			}
		}
	}
	return 0
}

func findSkillByID(s *Server, id int64) *store.Skill {
	skills, err := s.DB.ListSkills()
	if err != nil {
		return nil
	}
	for i := range skills {
		if skills[i].ID == id {
			return &skills[i]
		}
	}
	return nil
}
