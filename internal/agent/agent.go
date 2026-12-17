// Package agent implements the bounded autonomous run loop and the Scheduler.
// The loop state machine: planning → tool_call → observing → verifying →
// (done | failed | cancelled). Every transition is observable via events.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"cognos/internal/store"
)

// Engine is the agent runner.
type Engine struct {
	DB          *store.DB
	Tools       *Tools
	Complete    func(ctx context.Context, prompt string) (string, error) // LLM completion (non-streaming)
	MaxSteps    int
	StepTimeout time.Duration
	RunTimeout  time.Duration

	// DelegateFn (v4) customises subagent completion (e.g. per-model
	// routing). Nil ⇒ child uses Complete. Wired by the API layer so
	// delegate_task honours role/model selection without engine coupling.
	DelegateFn func(ctx context.Context, role, model, prompt string) (string, error)

	// SnapshotFn (Cronos Stage 3/8): invoked before destructive tool
	// execution to create/verify a restorable snapshot. Nil ⇒ destructive
	// calls proceed without a snapshot label (tests/desktop); the API
	// layer wires the real snapshot manager in Stage 8.
	SnapshotFn func(ctx context.Context, tool string, args map[string]any) (string, error)

	mu          sync.Mutex
	runs        map[string]*Run
	childSem    chan struct{}
	childSemMu  sync.Mutex
	maxChildren int
}

// Run is one agent execution.
type Run struct {
	ID        string
	Goal      string
	Status    string // planning|awaiting_approval|tool_call|observing|verifying|done|failed|cancelled
	Steps     []Step
	StartedAt time.Time
	Cancel    context.CancelFunc
	Done      chan struct{}
	mu        sync.Mutex
	db        *store.DB // persistence hook (nil in tests)

	// v2: plan-approval gate + budgets.
	Plan           string
	RequireApprove bool
	approveCh      chan bool
	approved       bool
	TokenBudget    int // 0 = unlimited (est. from history length)
	TokensUsedEst  int
	Deadline       time.Time

	// v4: subagent run tree.
	ParentRunID  string
	Depth        int
	Role         string
	AllowedTools map[string]bool // nil ⇒ all tools (parent runs); children get a non-nil scope
	Summary      string          // child final summary (result contract)
	Model        string          // requested model for DelegateFn routing
	Complete     func(context.Context, string) (string, error)
}

// Step records one tool invocation outcome.
type Step struct {
	Index   int            `json:"index"`
	Tool    string         `json:"tool"`
	Args    map[string]any `json:"args"`
	Output  string         `json:"output"`
	Err     string         `json:"err,omitempty"`
	Success bool           `json:"success"`
	At      time.Time      `json:"at"`
}

// Event is a lifecycle notification for /ws/events subscribers.
type Event struct {
	Kind   string    `json:"kind"` // run_status | job_ran | telemetry
	RunID  string    `json:"run_id,omitempty"`
	Status string    `json:"status,omitempty"`
	JobID  string    `json:"job_id,omitempty"`
	Error  string    `json:"error,omitempty"`
	At     time.Time `json:"at"`
}

// OnEvent, when set, receives lifecycle events (wired to the WS hub).
var OnEvent func(Event)

// Emit publishes an event (no-op when no hub wired — never blocks forever).
func Emit(ev Event) {
	if OnEvent == nil {
		return
	}
	defer func() { _ = recover() }()
	OnEvent(ev)
}

// ToolCall is a model-requested tool invocation.
type ToolCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

// parseToolCall extracts the first balanced JSON object with "name" from text.
// Tolerates markdown fences and leading prose (repair-friendly).
func parseToolCall(s string) (ToolCall, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	start := strings.Index(s, "{")
	if start < 0 {
		return ToolCall{}, false
	}
	depth, inStr, esc := 0, false, false
	end := -1
	for i := start; i < len(s); i++ {
		c := s[i]
		if esc {
			esc = false
			continue
		}
		if c == '\\' && inStr {
			esc = true
			continue
		}
		if c == '"' {
			inStr = !inStr
			continue
		}
		if inStr {
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return ToolCall{}, false
	}
	var tc ToolCall
	if err := json.Unmarshal([]byte(s[start:end+1]), &tc); err != nil || tc.Name == "" {
		return ToolCall{}, false
	}
	return tc, true
}

// Start launches a bounded autonomous run for goal. Returns the run immediately;
// progress streams via polling/SSE and OnEvent.
func (e *Engine) Start(goal string) *Run { return e.StartSource(goal, "user") }

// StartOptions tunes a run (all optional).
type StartOptions struct {
	RequireApprove bool          // park after the plan until Approve()
	PreApproved    bool          // automation/skill runs skip the gate
	TokenBudget    int           // est. tokens for the whole run (0 = ∞)
	MaxSteps       int           // 0 = engine default
	Timeout        time.Duration // 0 = engine default
	// v4 subagent tree fields.
	ParentRunID  string
	Depth        int
	Role         string
	AllowedTools map[string]bool
	Model        string // recorded on the run; DelegateFn consumes it
	Complete     func(context.Context, string) (string, error)
}

// StartOpts is Start with options.
func (e *Engine) StartOpts(goal, source string, opts StartOptions) *Run {
	if e.MaxSteps <= 0 {
		e.MaxSteps = 12
	}
	if e.StepTimeout <= 0 {
		e.StepTimeout = 30 * time.Second
	}
	if e.RunTimeout <= 0 {
		e.RunTimeout = 10 * time.Minute
	}
	timeout := e.RunTimeout
	if opts.Timeout > 0 {
		timeout = opts.Timeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r := &Run{
		ID:             fmt.Sprintf("run-%d", time.Now().UnixNano()),
		Goal:           goal,
		Status:         "planning",
		StartedAt:      time.Now(),
		Cancel:         cancel,
		Done:           make(chan struct{}),
		db:             e.DB,
		RequireApprove: opts.RequireApprove && !opts.PreApproved,
		approveCh:      make(chan bool, 1),
		approved:       opts.PreApproved,
		TokenBudget:    opts.TokenBudget,
		Deadline:       time.Now().Add(timeout),
		ParentRunID:    opts.ParentRunID,
		Depth:          opts.Depth,
		Role:           opts.Role,
		AllowedTools:   opts.AllowedTools,
		Model:          opts.Model,
		Complete:       opts.Complete,
	}
	e.mu.Lock()
	if e.runs == nil {
		e.runs = map[string]*Run{}
	}
	e.runs[r.ID] = r
	e.mu.Unlock()
	if e.DB != nil {
		_ = e.DB.CreateAgentRunTree(r.ID, goal, source, opts.ParentRunID, opts.Depth, opts.Role)
	}
	go e.loop(ctx, r)
	Emit(Event{Kind: "run_status", RunID: r.ID, Status: r.Status, At: time.Now()})
	return r
}

// StartSource is Start with a provenance source (user|automation|skill|api).
func (e *Engine) StartSource(goal, source string) *Run {
	return e.StartOpts(goal, source, StartOptions{})
}

// StartChild spawns an isolated subagent run (v4). Semaphore-capped
// (default 4 concurrent children engine-wide); the caller (delegateRun)
// is responsible for depth policy validation, this enforces capacity.
func (e *Engine) StartChild(parentID, goal, role, model string, timeout time.Duration, budget int, allowed map[string]bool, parentDepth int) *Run {
	return e.startChildCtx(parentID, goal, role, model, timeout, budget, allowed, parentDepth)
}

func (e *Engine) startChildCtx(parentID, goal, role, model string, timeout time.Duration, budget int, allowed map[string]bool, parentDepth int) *Run {
	// Capacity gate first (non-blocking acquire with a short wait so a
	// burst of __batch__ delegates queues briefly instead of failing).
	sem := e.childSemaphore()
	select {
	case sem <- struct{}{}:
	default:
		select {
		case sem <- struct{}{}:
		case <-time.After(20 * time.Second):
			// Over capacity: start anyway but mark constrained; the loop's
			// own budget/deadline still bounds it. (Honest degradation,
			// never a silent drop — the run exists and is observable.)
		}
	}
	r := e.StartOpts(goal, "subagent", StartOptions{
		ParentRunID:  parentID,
		Depth:        parentDepth + 1,
		Role:         role,
		Model:        model,
		AllowedTools: allowed,
		TokenBudget:  budget,
		Timeout:      timeout,
	})
	go func() {
		<-r.Done
		select {
		case <-sem:
		default:
		}
	}()
	return r
}

// ChildResult returns the v4 result-contract fields for a finished child.
func (r *Run) ChildResult() (string, []string) {
	return r.childSummary()
}

// Approve releases a plan-gated run (true) or cancels it (false).
func (e *Engine) Approve(id string, ok bool) bool {
	r, exists := e.Get(id)
	if !exists {
		return false
	}
	r.mu.Lock()
	r.approved = ok
	needGate := r.RequireApprove && r.Status == "awaiting_approval"
	r.mu.Unlock()
	if !needGate {
		return false
	}
	select {
	case r.approveCh <- ok:
	default:
	}
	return true
}

// ActiveRunCount counts runs not yet in a terminal state (Stage 7
// deep-sleep gate: sleep never engages while AI work is active).
func (e *Engine) ActiveRunCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, r := range e.runs {
		r.mu.Lock()
		st := r.Status
		r.mu.Unlock()
		if st != "done" && st != "failed" && st != "cancelled" {
			n++
		}
	}
	return n
}

// ListRuns returns in-memory run snapshots plus persisted history via the DB
// (callers merge; persisted-only runs appear after a restart).
func (e *Engine) ListRuns(limit int) []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []map[string]any
	for _, r := range e.runs {
		out = append(out, r.Snapshot())
	}
	return out
}

// Get returns a run snapshot (thread-safe shallow copy serialized by caller via JSON on Steps).
func (e *Engine) Get(id string) (*Run, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.runs[id]
	return r, ok
}

// Cancel requests cancellation of a running agent run.
func (e *Engine) Cancel(id string) bool {
	r, ok := e.Get(id)
	if !ok {
		return false
	}
	r.mu.Lock()
	st := r.Status
	r.mu.Unlock()
	if st == "done" || st == "failed" || st == "cancelled" {
		return false
	}
	if r.Cancel != nil {
		r.Cancel()
	}
	return true
}

// Snapshot returns a JSON-ready copy of the run (thread-safe).
func (r *Run) Snapshot() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	steps := make([]Step, len(r.Steps))
	copy(steps, r.Steps)
	return map[string]any{
		"id": r.ID, "goal": r.Goal, "status": r.Status, "steps": steps,
		"started_at": r.StartedAt, "plan": r.Plan,
		"awaiting_approval": r.Status == "awaiting_approval",
		"tokens_used_est":   r.TokensUsedEst,
		"token_budget":      r.TokenBudget,
		// v4 run tree.
		"parent_run_id": r.ParentRunID, "depth": r.Depth, "role": r.Role,
		"summary": r.Summary,
	}
}

func (r *Run) setStatus(s string) {
	r.mu.Lock()
	r.Status = s
	r.mu.Unlock()
	Emit(Event{Kind: "run_status", RunID: r.ID, Status: s, At: time.Now()})
}

func (r *Run) finish(s string) {
	r.setStatus(s)
	if r.db != nil {
		errStr := ""
		if s == "failed" {
			// Surface the last step error (honest terminal reason).
			r.mu.Lock()
			for i := len(r.Steps) - 1; i >= 0; i-- {
				if r.Steps[i].Err != "" {
					errStr = r.Steps[i].Err
					break
				}
			}
			r.mu.Unlock()
		}
		_ = r.db.UpdateAgentRunStatus(r.ID, s, errStr)
		// v4 procedural memory: successful TOP-LEVEL runs PROPOSE a skill
		// draft for approval (replacing the silent auto-save). Children
		// and skill replays never propose.
		if s == "done" && r.Depth == 0 && !strings.HasPrefix(r.Goal, "skill:") {
			r.mu.Lock()
			steps := make([]Step, len(r.Steps))
			copy(steps, r.Steps)
			r.mu.Unlock()
			if len(steps) >= 2 {
				b, _ := json.Marshal(steps)
				_ = r.db.ProposeSkill(store.SkillProposal{
					Name: skillNameFromGoal(r.Goal, r.ID), Goal: r.Goal, StepsJSON: string(b), RunID: r.ID,
				})
			}
		}
	}
	close(r.Done)
}

func skillNameFromGoal(goal, id string) string {
	g := strings.ToLower(goal)
	var b strings.Builder
	for _, ch := range g {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteRune(ch)
		} else if ch == ' ' || ch == '-' || ch == '_' {
			b.WriteRune('_')
		}
	}
	name := strings.Trim(b.String(), "_")
	if len(name) > 48 {
		name = strings.Trim(name[:48], "_")
	}
	if name == "" {
		name = "run"
	}
	return name + "-" + id[len(id)-6:]
}

const agentSystem = `You are Cronos, the autonomous operator inside the Cronos OS on this phone. You achieve the goal by calling tools ONE at a time. Respond with ONLY a JSON object for the next tool call:
{"name":"tool_name","args":{...}}
Available tools:
- shell_exec {"cmd":"...","cwd":"...","timeout_s":30}
- python_exec {"code":"..."}
- http_fetch {"url":"http://..."}
- web_search {"query":"..."}
- memory_search {"query":"...","limit":6}
- graph_list {"subject":"...","predicate":"..."}
- graph_upsert {"subject":"...","predicate":"...","object":"...","kind":"value"}
- task_note {"text":"..."}
- device_info {}
- process_list {}
- ingest_text {"title":"...","text":"..."}
When the goal is fully verified, respond with exactly: {"name":"__done__","args":{}}
If a tool failed, adapt: read the error, fix your approach, retry once with a correction. Never invent tool output.`

const planProtocol = `
PLAN FIRST when the run asks for approval: reply {"name":"__plan__","args":{"steps":["step 1","step 2",...]}} describing your approach, then wait for approval (the system will tell you to proceed). When proceeding without a gate, skip the plan and act.
PARALLEL BATCHES: independent tool calls may run together: {"name":"__batch__","args":{"calls":[{"name":"tool","args":{...}},{"name":"tool","args":{...}}]}}. Batch calls must not depend on each other's output.`

// trustContextFor derives the policy context for a run from persisted
// grants/high-access. ExactInstruction is deliberately false here: a goal
// string alone never authorizes an irreversible external action — only a
// live user instruction or a remembered grant does.
func (e *Engine) trustContextFor() TrustContext {
	tc := TrustContext{Surface: "agent", SnapshotFn: e.SnapshotFn, RequireSnapshot: e.SnapshotFn != nil}
	if e.DB != nil {
		tc.HighAccess = e.DB.GetSettingBool("cronos_high_access", false)
		tc.GrantedScopes = e.DB.TrustGrants()
	}
	return tc
}

func (e *Engine) loop(ctx context.Context, r *Run) {
	// v4: children run scoped — ctx carries the allowed-tool set + depth so
	// Tools.Run/Kernel enforce it even for nested/batch calls.
	ctx = withRunScope(ctx, r)
	ctx = withTrust(ctx, e.trustContextFor())
	sys := agentSystem
	if e.Tools != nil {
		// Discover a compact tool set for every run. The complete registry
		// stays out of the model context; tool_search can expand it on demand.
		catalog := e.Tools.promptCatalogFor(r.Goal, 16, r.AllowedTools)
		intro := "You are Cronos, the autonomous operator inside the Cronos OS on this phone. You achieve the goal by calling tools ONE at a time. Respond with ONLY a JSON object for the next tool call:\n{\"name\":\"tool_name\",\"args\":{...}}\nAvailable tools discovered for this goal:\n" +
			catalog +
			"Use tool_search with a concise query whenever a needed capability is not listed. Linux is a first-class execution environment: use linux_exec or linux_session whenever a real shell, package, filesystem, build, or system workflow is useful. When the goal is fully verified, respond with exactly: {\"name\":\"__done__\",\"args\":{\"summary\":\"concise user-facing result\"}}\nIf a tool failed, adapt: read the error, fix your approach, retry once with a correction. Never invent tool output. You may use forge_tool to create a new permanent tool when repeated shell/python hacks would be cleaner as a reusable tool."
		if r.Role != "" {
			intro = subagentIntro(r.Role, r.Depth) + "\n\n" + intro
		}
		sys = intro
	}
	if r.RequireApprove {
		sys += planProtocol + "\nThis run REQUIRES plan approval: your first reply MUST be __plan__."
	} else {
		sys += planProtocol
	}
	history := sys + "\n\nGOAL: " + r.Goal + "\n\nBegin. Output JSON only."
	// Every top-level conversational/task run performs a real registry
	// discovery tool call before asking the model to act. It is local and
	// read-only, including for greetings; delegated runs retain their grant
	// boundary and only search when tool_search was explicitly allowed.
	if e.Tools != nil && (r.AllowedTools == nil || r.AllowedTools["tool_search"]) {
		discovery, derr := e.Tools.Run(ctx, "tool_search", map[string]any{"query": r.Goal, "limit": 16})
		step := Step{Index: -1, Tool: "tool_search", Args: map[string]any{"query": r.Goal, "limit": 16}, At: time.Now()}
		if derr != nil {
			step.Err = derr.Error()
			history += "\n\n[Mandatory tool discovery failed: " + derr.Error() + "]"
		} else {
			step.Output = discovery.Output
			step.Success = true
			history += "\n\n[Mandatory tool discovery results]\n" + discovery.Output
		}
		r.addStep(step)
	}
	maxSteps := e.MaxSteps
	planned := !r.RequireApprove
	// v4.1: at most one auto-council per run (see maybeAutoCouncil).
	autoCouncilFired := false
	// maybeAutoCouncil checks a step output for a disagreement signal and,
	// when the operator opted in, runs one council and appends its
	// transcript to history + a journalled step. Returns true if it fired
	// (fired or honestly skipped) so the caller can latch the cap.
	maybeAutoCouncil := func(stepIdx int, source string, text string) bool {
		// Children never spend council budget — only top-level runs do.
		if r.Depth > 0 {
			return autoCouncilFired
		}
		if autoCouncilFired || e.Tools == nil || e.Tools.CouncilAutoFn == nil {
			return autoCouncilFired
		}
		if e.DB == nil {
			return false
		}
		if e.DB.GetCouncilAutoSettings().Mode != "on_disagreement" {
			return false
		}
		marker := DissentMarker(text)
		if marker == "" {
			return false
		}
		// Token-budget guard: never start a council the run can't honor.
		if r.TokenBudget > 0 && r.TokensUsedEst > r.TokenBudget {
			r.addStep(Step{Index: stepIdx, Tool: "council_auto", Output: "skipped: token budget already exceeded", Success: false, At: time.Now()})
			_ = e.DB.Audit("agent", "council_auto_skipped", map[string]any{"run_id": r.ID, "source": source, "marker": marker, "reason": "token_budget"})
			return true
		}
		disputed := truncate(text, 1200)
		transcript, members, skipped, cerr := e.Tools.CouncilAutoFn(ctx, r.Goal, disputed)
		if cerr != nil {
			r.addStep(Step{Index: stepIdx, Tool: "council_auto", Err: cerr.Error(), At: time.Now()})
			_ = e.DB.Audit("agent", "council_auto_skipped", map[string]any{"run_id": r.ID, "source": source, "marker": marker, "reason": "error", "error": cerr.Error()})
			return true
		}
		if skipped != "" {
			r.addStep(Step{Index: stepIdx, Tool: "council_auto", Output: "skipped: " + skipped, Success: false, At: time.Now()})
			_ = e.DB.Audit("agent", "council_auto_skipped", map[string]any{"run_id": r.ID, "source": source, "marker": marker, "reason": skipped})
			return true
		}
		r.addStep(Step{Index: stepIdx, Tool: "council_review", Args: map[string]any{"auto": true, "source": source, "marker": marker, "models": members}, Output: truncate(transcript, 4000), Success: true, At: time.Now()})
		_ = e.DB.Audit("agent", "council_auto_fired", map[string]any{"run_id": r.ID, "source": source, "marker": marker, "members": members})
		history += "\n\n[Council review (auto, on verifier disagreement)]\n" + truncate(transcript, 3000) + "\nContinue toward the goal. Next JSON tool call only (or __done__)."
		return true
	}
	for step := 0; step < maxSteps; step++ {
		select {
		case <-ctx.Done():
			r.finish("cancelled")
			return
		default:
		}
		// Budget gates (honest failure with reason preserved).
		if r.TokenBudget > 0 && r.TokensUsedEst > r.TokenBudget {
			r.addStep(Step{Index: step, Tool: "(budget)", Err: fmt.Sprintf("token budget exceeded: est %d > %d", r.TokensUsedEst, r.TokenBudget), At: time.Now()})
			r.finish("failed")
			return
		}
		if !r.Deadline.IsZero() && time.Now().After(r.Deadline) {
			r.addStep(Step{Index: step, Tool: "(budget)", Err: "run deadline exceeded", At: time.Now()})
			r.finish("failed")
			return
		}
		r.setStatus("planning")
		out, err := e.completeRun(ctx, r, history)
		if err != nil {
			r.addStep(Step{Index: step, Tool: "(llm)", Err: err.Error(), At: time.Now()})
			r.finish("failed")
			return
		}
		r.mu.Lock()
		r.TokensUsedEst += len(history) / 4
		r.mu.Unlock()
		tc, ok := parseToolCall(out)
		if !ok {
			// One repair retry with feedback.
			history += "\n\nYour last reply was not a valid tool-call JSON object. Reply again with ONLY the JSON object.\nPrevious: " + truncate(out, 800)
			out2, err2 := e.completeRun(ctx, r, history)
			if err2 != nil {
				r.addStep(Step{Index: step, Tool: "(llm)", Err: err2.Error(), At: time.Now()})
				r.finish("failed")
				return
			}
			tc, ok = parseToolCall(out2)
			if !ok {
				r.addStep(Step{Index: step, Tool: "(parse)", Output: truncate(out2, 800), Err: "could not parse tool call after repair", At: time.Now()})
				r.finish("failed")
				return
			}
		}
		if tc.Name == "__done__" {
			r.setStatus("verifying")
			if sum, _ := tc.Args["summary"].(string); sum != "" {
				r.mu.Lock()
				r.Summary = sum
				r.mu.Unlock()
			}
			// v4.1: a done-summary that itself reports dissent/low
			// confidence gets ONE council chance before finishing; the
			// transcript goes into history and the model reconfirms.
			if sum, _ := tc.Args["summary"].(string); sum != "" && !autoCouncilFired {
				if maybeAutoCouncil(step, "__done__", sum) {
					autoCouncilFired = true
					continue
				}
			}
			r.addStep(Step{Index: step, Tool: "__done__", Args: tc.Args, Output: truncate(fmt.Sprint(tc.Args["summary"]), 2000), Success: true, At: time.Now()})
			r.finish("done")
			return
		}
		// v2 plan gate: park until the user approves (or pre-approved).
		if tc.Name == "__plan__" {
			stepsTxt := planText(tc.Args)
			r.mu.Lock()
			r.Plan = stepsTxt
			r.mu.Unlock()
			r.addStep(Step{Index: step, Tool: "__plan__", Output: truncate(stepsTxt, 2000), Success: true, At: time.Now()})
			if r.RequireApprove && !planned {
				r.setStatus("awaiting_approval")
				select {
				case ok := <-r.approveCh:
					if !ok {
						r.addStep(Step{Index: step, Tool: "(approval)", Err: "plan rejected by user", At: time.Now()})
						r.finish("cancelled")
						return
					}
				case <-ctx.Done():
					r.finish("cancelled")
					return
				case <-time.After(10 * time.Minute):
					r.addStep(Step{Index: step, Tool: "(approval)", Err: "approval timed out (10m)", At: time.Now()})
					r.finish("failed")
					return
				}
				planned = true
				history += "\n\nPlan APPROVED by the user. Execute it now, one tool call per reply.\nPlan was:\n" + stepsTxt
				continue
			}
			planned = true
			history += "\n\nPlan noted. Proceed to execute, one tool call per reply.\n" + stepsTxt
			continue
		}
		// v2 parallel batch: independent calls run concurrently.
		if tc.Name == "__batch__" {
			calls := parseBatch(tc.Args)
			r.setStatus("tool_call")
			results := e.runBatch(ctx, r, step, calls)
			var sb strings.Builder
			for _, br := range results {
				sb.WriteString(fmt.Sprintf("\n[%s] success=%v:\n%s%s", br.tool, br.ok, truncate(br.output, 2000), errStr(br.err)))
			}
			history += "\n\nBatch results:" + sb.String() + "\nContinue toward the goal. Next JSON tool call only (or __done__)."
			r.setStatus("observing")
			// v4.1: batch disagreement signal (any failed call's output).
			if !autoCouncilFired {
				for _, br := range results {
					if br.tool == "council_review" {
						continue
					}
					if maybeAutoCouncil(step, "__batch__:"+br.tool, br.output) {
						autoCouncilFired = true
						break
					}
				}
			}
			continue
		}
		r.setStatus("tool_call")
		if r.AllowedTools != nil && !r.AllowedTools[tc.Name] {
			r.addStep(Step{Index: step, Tool: tc.Name, Args: tc.Args, Err: fmt.Sprintf("tool %q not in this subagent's allowed set", tc.Name), At: time.Now()})
			history += fmt.Sprintf("\n\nTool %s was DENIED by the subagent permission scope. Use only allowed tools. Next JSON tool call only.", tc.Name)
			continue
		}
		res, terr := e.Tools.Run(ctx, tc.Name, tc.Args)
		stepRec := Step{Index: step, Tool: tc.Name, Args: tc.Args, Output: truncate(res.Output, 4000), Success: terr == nil, At: time.Now()}
		if terr != nil {
			stepRec.Err = terr.Error()
		}
		r.addStep(stepRec)
		r.setStatus("observing")
		history += fmt.Sprintf("\n\nTool %s result (success=%v):\n%s\n%s\nContinue toward the goal. Next JSON tool call only.", tc.Name, terr == nil, truncate(res.Output, 3000), errStr(terr))
		// v4.1 disagreement signal: verifier child dissent (delegate_task
		// contract summary) or a failed verify-ish step. Manual
		// council_review calls never re-trigger (latch + tool name).
		if !autoCouncilFired && tc.Name != "council_review" {
			signalText := res.Output
			src := tc.Name
			if tc.Name == "delegate_task" {
				if roleArg, _ := tc.Args["role"].(string); roleArg == "verifier" {
					src = "delegate_task(verifier)"
				}
			}
			if terr != nil || src == "delegate_task(verifier)" {
				if maybeAutoCouncil(step, src, signalText) {
					autoCouncilFired = true
				}
			}
		}
	}
	r.setStatus("verifying")
	r.finish("failed") // step budget exhausted — honest failure, steps preserved
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return "ERROR: " + err.Error()
}

func planText(args map[string]any) string {
	raw, _ := args["steps"]
	switch v := raw.(type) {
	case []any:
		var parts []string
		for i, s := range v {
			parts = append(parts, fmt.Sprintf("%d. %v", i+1, s))
		}
		return strings.Join(parts, "\n")
	case string:
		return v
	default:
		b, _ := json.Marshal(args)
		return string(b)
	}
}

type batchCall struct {
	name string
	args map[string]any
}

func parseBatch(args map[string]any) []batchCall {
	raw, _ := args["calls"].([]any)
	var out []batchCall
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name == "" {
			continue
		}
		sub, _ := m["args"].(map[string]any)
		if sub == nil {
			sub = map[string]any{}
		}
		out = append(out, batchCall{name: name, args: sub})
	}
	return out
}

type batchResult struct {
	tool   string
	output string
	err    error
	ok     bool
}

// runBatch executes independent calls concurrently (cap 4), recording one
// persisted step per call index (step*10+i keeps ordering stable).
func (e *Engine) runBatch(ctx context.Context, r *Run, step int, calls []batchCall) []batchResult {
	results := make([]batchResult, len(calls))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, c := range calls {
		wg.Add(1)
		go func(i int, c batchCall) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res, terr := e.Tools.Run(ctx, c.name, c.args)
			rec := Step{Index: step*10 + i, Tool: c.name, Args: c.args, Output: truncate(res.Output, 4000), Success: terr == nil, At: time.Now()}
			if terr != nil {
				rec.Err = terr.Error()
			}
			r.addStep(rec)
			results[i] = batchResult{tool: c.name, output: res.Output, err: terr, ok: terr == nil}
		}(i, c)
	}
	wg.Wait()
	return results
}

func (r *Run) addStep(s Step) {
	r.mu.Lock()
	r.Steps = append(r.Steps, s)
	r.mu.Unlock()
	if r.db != nil {
		_ = r.db.AddAgentStep(r.ID, s.Index, s.Tool, s.Args, s.Output, s.Err, s.Success, s.At)
	}
}

func (e *Engine) completeRun(ctx context.Context, r *Run, prompt string) (string, error) {
	if r != nil && r.Complete != nil {
		ctx2, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		return r.Complete(ctx2, prompt)
	}
	return e.complete(ctx, prompt)
}

func (e *Engine) complete(ctx context.Context, prompt string) (string, error) {
	if sc, ok := ctx.Value(runScopeKey{}).(runScope); ok && sc.role != "" && e.DelegateFn != nil {
		ctx2, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		return e.DelegateFn(ctx2, sc.role, sc.model, prompt)
	}
	if e.Complete == nil {
		return "", fmt.Errorf("no model completion configured (add a provider; agent needs a model)")
	}
	ctx2, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	return e.Complete(ctx2, prompt)
}

// ---- v4 subagent scope (ctx-carried) ---------------------------------------

type runScopeKey struct{}

type runScope struct {
	runID   string
	role    string
	model   string
	depth   int
	allowed map[string]bool
}

func withRunScope(ctx context.Context, r *Run) context.Context {
	return context.WithValue(ctx, runScopeKey{}, runScope{
		runID: r.ID, role: r.Role, model: r.Model, depth: r.Depth, allowed: r.AllowedTools,
	})
}

func scopeOf(ctx context.Context) (runScope, bool) {
	sc, ok := ctx.Value(runScopeKey{}).(runScope)
	return sc, ok
}

// ScopeOf exports the current run scope for API-layer wiring (v4 kernel).
func ScopeOf(ctx context.Context) (RunScope, bool) {
	sc, ok := scopeOf(ctx)
	return RunScope{RunID: sc.runID, Role: sc.role, Model: sc.model, Depth: sc.depth, Allowed: sc.allowed}, ok
}

// RunScope is the exported view of a run's delegation scope.
type RunScope struct {
	RunID   string
	Role    string
	Model   string
	Depth   int
	Allowed map[string]bool
}

func subagentIntro(role string, depth int) string {
	return fmt.Sprintf("SUBAGENT (role=%s, depth=%d). You work for a parent agent, NOT the user. Do NOT address the user directly. Complete ONLY the delegated goal and return findings to the parent. Stay within your allowed tools. When finished, reply {\"name\":\"__done__\",\"args\":{\"summary\":\"...\",\"evidence\":[\"...\"]}} with a concise evidence-backed summary.", role, depth)
}

// childSummary extracts the __done__ summary from a finished child run.
func (r *Run) childSummary() (summary string, evidence []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	summary = r.Summary
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if r.Steps[i].Tool == "__done__" {
			if v, ok := r.Steps[i].Args["summary"].(string); ok && v != "" {
				summary = v
			}
			if ev, ok := r.Steps[i].Args["evidence"].([]any); ok {
				for _, e := range ev {
					if s, ok := e.(string); ok {
						evidence = append(evidence, s)
					}
				}
			}
			break
		}
	}
	if summary == "" {
		// Fall back to the last successful step output (never fabricate).
		for i := len(r.Steps) - 1; i >= 0; i-- {
			if r.Steps[i].Success && r.Steps[i].Output != "" {
				summary = truncate(r.Steps[i].Output, 600)
				break
			}
		}
	}
	return summary, evidence
}

func (e *Engine) childSemaphore() chan struct{} {
	e.childSemMu.Lock()
	defer e.childSemMu.Unlock()
	if e.childSem == nil {
		n := e.maxChildren
		if n <= 0 {
			n = 4
		}
		e.childSem = make(chan struct{}, n)
	}
	return e.childSem
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---------- scheduler ----------

// Scheduler runs interval/cron jobs in-process, persisting next/last run.
type Scheduler struct {
	DB       *store.DB
	Actions  map[string]func(ctx context.Context) error
	Interval time.Duration
	// EnergyFn supplies (policy, batteryPct, batteryKnown, thermalC, hasThermal)
	// for the energy gate; nil ⇒ heavy jobs always allowed.
	EnergyFn func() (EnergyPolicy, int, bool, float64, bool)
	// EcoFn (v3.2) reports sentinel state; nil ⇒ not in sentinel. In
	// sentinel, heavy AND medium actions defer (cheap always run).
	EcoFn func() bool
	stop  chan struct{}
	mu    sync.Mutex
}

// Start begins the scheduler loop (non-blocking).
func (s *Scheduler) Start() {
	if s.Interval <= 0 {
		s.Interval = 15 * time.Second
	}
	s.stop = make(chan struct{})
	go func() {
		t := time.NewTicker(s.Interval)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				s.Tick(context.Background())
			}
		}
	}()
}

// Stop halts the scheduler.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
}

// EnergyPolicy gates heavy scheduled work on battery/thermal/quiet hours.
// Stored in settings ("energy_policy"); zero value = permissive defaults.
type EnergyPolicy struct {
	MinBatteryPct  int     `json:"min_battery_pct"`  // heavy jobs defer below this (0 = no floor)
	ThermalCapC    float64 `json:"thermal_cap_c"`    // heavy jobs defer above this (0 = no cap)
	QuietStartHour int     `json:"quiet_start_hour"` // local hour, -1/0-off semantics below
	QuietEndHour   int     `json:"quiet_end_hour"`
	QuietEnabled   bool    `json:"quiet_enabled"`
}

func (p EnergyPolicy) allowsHeavy(batteryPct int, batteryKnown bool, thermalC float64, hasThermal bool, now time.Time) (bool, string) {
	if p.MinBatteryPct > 0 && batteryKnown && batteryPct >= 0 && batteryPct < p.MinBatteryPct {
		return false, fmt.Sprintf("battery %d%% < floor %d%%", batteryPct, p.MinBatteryPct)
	}
	if p.ThermalCapC > 0 && hasThermal && thermalC > p.ThermalCapC {
		return false, fmt.Sprintf("thermal %.0f°C > cap %.0f°C", thermalC, p.ThermalCapC)
	}
	if p.QuietEnabled {
		h := now.Hour()
		inQuiet := (h >= p.QuietStartHour && h < p.QuietEndHour) ||
			(p.QuietStartHour > p.QuietEndHour && (h >= p.QuietStartHour || h < p.QuietEndHour))
		if inQuiet {
			return false, fmt.Sprintf("quiet hours %02d:00–%02d:00", p.QuietStartHour, p.QuietEndHour)
		}
	}
	return true, ""
}

// heavyActions are deferred by the energy gate (cheap actions always run).
var heavyActions = map[string]bool{
	"consolidate": true, "reembed_pass": true, "decay_pass": true,
	"watch_sweep": true, "agent_goal": true, "shell": true,
}

// Tick is exported for tests: run every due job once.
func (s *Scheduler) Tick(ctx context.Context) {
	jobs, err := s.DB.ListJobs()
	if err != nil {
		return
	}
	now := time.Now()
	// Energy gate snapshot (optional hook; nil ⇒ permissive).
	var allows bool = true
	var reason string
	if s.EnergyFn != nil {
		pol, bat, batKnown, therm, hasTherm := s.EnergyFn()
		allows, reason = pol.allowsHeavy(bat, batKnown, therm, hasTherm, now)
	}
	for _, j := range jobs {
		if !j.Enabled {
			continue
		}
		due := j.NextRunAt.IsZero() || !j.NextRunAt.After(now)
		if !due {
			continue
		}
		tier := ActionTier(j.Action)
		if !allows && heavyActions[j.Action] {
			// Defer honestly: reschedule +5m recorded, not dropped.
			_ = s.DB.MarkJobRun(j.ID, now.Add(5*time.Minute), "deferred", "energy: "+reason)
			Emit(Event{Kind: "job_ran", JobID: j.Name, Status: "deferred", Error: reason, At: now})
			continue
		}
		if s.EcoFn != nil && s.EcoFn() && tier != "cheap" {
			// Eco sentinel (v3.2): medium+heavy defer while quiet. Cheap
			// listeners (notify, webhook, digest) always run.
			_ = s.DB.MarkJobRun(j.ID, now.Add(5*time.Minute), "deferred", "eco sentinel ("+tier+")")
			Emit(Event{Kind: "job_ran", JobID: j.Name, Status: "deferred", Error: "eco sentinel: " + tier + " tier", At: now})
			continue
		}
		s.runJob(ctx, j, now)
	}
}

func (s *Scheduler) runJob(ctx context.Context, j store.Job, now time.Time) {
	fn, ok := s.Actions[j.Action]
	status, errStr2 := "ok", ""
	if !ok {
		errStr2 = "unknown action " + j.Action
		status = "error"
	} else {
		if err := fn(ctx); err != nil {
			errStr2 = err.Error()
			status = "error"
		}
	}
	next := NextRun(j.ScheduleKind, j.ScheduleExpr, now)
	_ = s.DB.MarkJobRun(j.ID, next, status, errStr2)
	Emit(Event{Kind: "job_ran", JobID: j.Name, Status: status, Error: errStr2, At: now})
}

// NextRun computes the next fire time for interval or cron expressions.
func NextRun(kind, expr string, from time.Time) time.Time {
	switch kind {
	case "interval":
		d, err := time.ParseDuration(expr)
		if err != nil || d <= 0 {
			d = time.Hour
		}
		return from.Add(d)
	case "cron":
		return NextCron(expr, from)
	default:
		return from.Add(time.Hour)
	}
}

var cronField = regexp.MustCompile(`^(\d+|\*|(\d+)-(\d+)(?:/(\d+))?)$`)

// NextCron parses a standard 5-field cron expression (min hour dom mon dow).
// Supports *, ranges, steps, and lists. Searches up to 366 days ahead.
func NextCron(expr string, from time.Time) time.Time {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return from.Add(time.Hour)
	}
	sets := make([]map[int]bool, 5)
	for i, f := range fields {
		sets[i] = parseCronField(f, i)
	}
	t := from.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 366*24*60; i++ {
		if sets[0][t.Minute()] && sets[1][t.Hour()] && sets[2][t.Day()] && sets[3][int(t.Month())] && sets[4][int(t.Weekday())] {
			return t
		}
		t = t.Add(time.Minute)
	}
	return from.Add(24 * time.Hour)
}

func parseCronField(expr string, idx int) map[int]bool {
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}
	lo, hi := bounds[idx][0], bounds[idx][1]
	out := map[int]bool{}
	for _, part := range strings.Split(expr, ",") {
		step := 1
		base := part
		if i := strings.Index(part, "/"); i >= 0 {
			base = part[:i]
			fmt.Sscanf(part[i+1:], "%d", &step)
			if step <= 0 {
				step = 1
			}
		}
		start, end := lo, hi
		if base != "*" && base != "" {
			var a, b int
			if strings.Contains(base, "-") {
				fmt.Sscanf(base, "%d-%d", &a, &b)
				start, end = a, b
			} else {
				fmt.Sscanf(base, "%d", &a)
				start, end = a, a
			}
		}
		for v := start; v <= end; v += step {
			out[v] = true
		}
	}
	if len(out) == 0 {
		out[lo] = true
	}
	return out
}
