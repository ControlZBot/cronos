package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"cognos/internal/store"
)

// ---------- Cronos Stage 10: skill learning + tool-forging lifecycle ----------
//
// Where a repeatable task is performed successfully, Cronos distills a
// procedural skill (goal + typed steps + capability fingerprint +
// source-run provenance). New skills start SANDBOXED: registered for
// this process/session only, restricted tier, exactly like an unapproved
// forged tool. Promotion to permanent requires a verified successful
// run of the skill itself AND explicit user approval of its content
// hash (same identity as forged tools). Disable/retire stops replay.

const (
	SkillStateSandbox   = "sandbox"
	SkillStatePermanent = "permanent"
	SkillStateDisabled  = "disabled"
	SkillStateRetired   = "retired"
)

// SkillStep is one typed, replayable step distilled from a run.
type SkillStep struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
	// Note explains the step in plain language (from the run goal).
	Note string `json:"note,omitempty"`
}

// ParseSkillSteps decodes a stored steps_json tolerantly (legacy skills
// saved free-form JSON arrays of {tool,args} or plain strings).
func ParseSkillSteps(stepsJSON string) []SkillStep {
	stepsJSON = strings.TrimSpace(stepsJSON)
	if stepsJSON == "" || stepsJSON == "[]" {
		return nil
	}
	var typed []SkillStep
	if err := json.Unmarshal([]byte(stepsJSON), &typed); err == nil {
		var out []SkillStep
		for _, s := range typed {
			s.Tool = strings.TrimSpace(s.Tool)
			if s.Tool == "" {
				continue
			}
			if s.Args == nil {
				s.Args = map[string]any{}
			}
			out = append(out, s)
		}
		return out
	}
	// Legacy string steps → note-only placeholders (not replayable).
	var strs []string
	if err := json.Unmarshal([]byte(stepsJSON), &strs); err == nil {
		var out []SkillStep
		for _, s := range strs {
			if strings.TrimSpace(s) != "" {
				out = append(out, SkillStep{Note: s})
			}
		}
		return out
	}
	return nil
}

// CapabilitiesOf returns the sorted distinct tool names a step list needs.
func CapabilitiesOf(steps []SkillStep) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range steps {
		if s.Tool != "" && !seen[s.Tool] {
			seen[s.Tool] = true
			out = append(out, s.Tool)
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// SkillContentHash is the approval identity for a skill (steps+goal+
// capabilities). Any content change invalidates approval, like tools.
func SkillContentHash(goal string, steps []SkillStep, caps []string) string {
	payload := map[string]any{"goal": goal, "steps": steps, "capabilities": caps}
	b, _ := json.Marshal(payload)
	return hashBytes(b)
}

// DistillRun builds a sandboxed skill from a successful persisted run.
// Only successful steps are kept; failed/no-op steps are dropped and the
// gap is recorded in the returned note (honesty over completeness).
func DistillRun(db *store.DB, runID, skillName string) (store.Skill, string, error) {
	if db == nil {
		return store.Skill{}, "", fmt.Errorf("skill store unavailable")
	}
	rec, steps, err := db.GetAgentRun(runID)
	if err != nil {
		return store.Skill{}, "", fmt.Errorf("run %q: %w", runID, err)
	}
	if rec.Status != "done" {
		return store.Skill{}, "", fmt.Errorf("run %q did not succeed (status %s) — skills distill from verified successes only", runID, rec.Status)
	}
	var distilled []SkillStep
	dropped := 0
	for _, s := range steps {
		if !s.Success || strings.TrimSpace(s.Tool) == "" || strings.HasPrefix(s.Tool, "__") {
			dropped++
			continue
		}
		var args map[string]any
		_ = json.Unmarshal([]byte(s.ArgsJSON), &args)
		if args == nil {
			args = map[string]any{}
		}
		distilled = append(distilled, SkillStep{Tool: s.Tool, Args: args})
	}
	if len(distilled) == 0 {
		return store.Skill{}, "", fmt.Errorf("run %q has no successful tool steps to distill", runID)
	}
	name := strings.TrimSpace(skillName)
	if name == "" {
		name = slugifySkillName(rec.Goal)
	}
	caps := CapabilitiesOf(distilled)
	stepsJSON, _ := json.Marshal(distilled)
	capsJSON, _ := json.Marshal(caps)
	sk := store.Skill{
		Name: name, Goal: rec.Goal, StepsJSON: string(stepsJSON),
		SourceRunID: runID, CapabilitiesJSON: string(capsJSON), State: SkillStateSandbox,
	}
	id, err := db.UpsertSkill(sk)
	if err != nil {
		return store.Skill{}, "", err
	}
	sk.ID = id
	if existing, ok, _ := db.GetSkillByName(name); ok && existing != nil {
		// UpsertSkill does not reset state on conflict for updates via
		// SetSkillState path; a fresh distill always (re)sandboxes.
		_ = db.SetSkillState(id, SkillStateSandbox)
		sk.State = SkillStateSandbox
	}
	note := fmt.Sprintf("distilled %d steps from run %s (%d steps dropped: failed/meta)", len(distilled), runID, dropped)
	return sk, note, nil
}

func slugifySkillName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastUS := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUS = false
		} else if !lastUS && b.Len() > 0 {
			b.WriteByte('_')
			lastUS = true
		}
	}
	name := strings.Trim(b.String(), "_")
	if len(name) > 48 {
		name = strings.Trim(name[:48], "_")
	}
	if name == "" {
		name = "distilled-skill"
	}
	return name
}

// SkillHashOf exposes the approval/content hash for API listing.
func SkillHashOf(sk store.Skill) string { return skillHashFor(sk) }

// skillHashFor computes the approval hash of a stored skill.
func skillHashFor(sk store.Skill) string {
	steps := ParseSkillSteps(sk.StepsJSON)
	var caps []string
	_ = json.Unmarshal([]byte(sk.CapabilitiesJSON), &caps)
	if len(caps) == 0 {
		caps = CapabilitiesOf(steps)
	}
	return SkillContentHash(sk.Goal, steps, caps)
}

// RegisterSkillSandbox registers a skill runner for this process only.
// Sandbox skills run restricted: external/destructive steps still pass
// the trust gate at execution time (Tools.Run), never pre-approved.
func (t *Tools) RegisterSkillSandbox(sk store.Skill) {
	steps := ParseSkillSteps(sk.StepsJSON)
	runner := func(ctx context.Context, args map[string]any) (Result, error) {
		return t.replaySkillSteps(ctx, sk, steps, args)
	}
	t.RegisterSkill("skill:"+sk.Name, runner)
}

// replaySkillSteps executes distilled steps in order through the gated
// Tools.Run path (validation + trust apply per step).
func (t *Tools) replaySkillSteps(ctx context.Context, sk store.Skill, steps []SkillStep, _ map[string]any) (Result, error) {
	if len(steps) == 0 {
		return Result{}, fmt.Errorf("skill %q has no replayable steps (legacy note-only skill — run it as a goal instead)", sk.Name)
	}
	var b strings.Builder
	for i, s := range steps {
		if s.Tool == "" {
			fmt.Fprintf(&b, "%d. (note) %s\n", i+1, s.Note)
			continue
		}
		res, err := t.Run(ctx, s.Tool, s.Args)
		if err != nil {
			return Result{Output: b.String()}, fmt.Errorf("skill %q step %d (%s) failed: %w", sk.Name, i+1, s.Tool, err)
		}
		fmt.Fprintf(&b, "%d. %s → %s\n", i+1, s.Tool, truncate(res.Output, 300))
	}
	return Result{Output: b.String()}, nil
}

// SkillApprovalKey namespaces skill approvals away from tool approvals
// while reusing the same name@hash settings storage.
func SkillApprovalKey(name string) string { return "skill:" + name }

// IsSkillApproved reports whether skill@hash is user-approved.
func (t *Tools) IsSkillApproved(sk store.Skill) bool {
	return t.IsApproved(SkillApprovalKey(sk.Name), skillHashFor(sk))
}

// ApproveSkill records approval for the skill's current content hash.
func (t *Tools) ApproveSkill(sk store.Skill) {
	t.SetApproved(SkillApprovalKey(sk.Name), skillHashFor(sk), true)
}

// hashBytes is a tiny SHA-256 hex helper (agent package-local).
func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
