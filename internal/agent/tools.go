package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cognos/internal/ingest"
	"cognos/internal/store"
)

// Tools is the agent tool registry. Every tool returns structured output and a
// non-nil error on failure — results are never fabricated.
type Tools struct {
	DB          *store.DB
	DataDir     string
	SearchURL   string // optional SearXNG-compatible endpoint; "" ⇒ web_search unavailable honestly
	TelemetryFn func() map[string]any
	ProcessFn   func() []map[string]any

	// Eco (v3.2) gates cold-tier tools in sentinel mode. Nil ⇒ no gating
	// (tests, mcp-serve boot without the controller wired).
	Eco *EcoController

	// Dynamic extension points (Tier 1): custom manifest tools, MCP tools,
	// skills-as-tools, linux_exec. Guarded by mu; Run consults them after the
	// built-in switch misses.
	// NotifyFn, when set, receives notifications (forge installs, etc.).
	NotifyFn func(title, body, kind string)

	// DeviceBridgeFn (v3.1) talks to the Android wrapper's ContentProvider
	// bridge (calendar/contacts/share). Nil ⇒ honest "bridge unavailable".
	DeviceBridgeFn func(ctx context.Context, op string, args map[string]any) (map[string]any, error)
	// ImageUnderstandFn delegates visual analysis to an available vision
	// provider independently of the primary chat model.
	ImageUnderstandFn func(ctx context.Context, attachmentID int64, prompt string) (Result, error)

	// SignalsFn (v3.3) returns the latest wrapper-pushed device signals
	// (screen/charging/battery + freshness) for device_info. Nil ⇒ omitted.
	SignalsFn func() map[string]any

	// TodayFn (v3.5) returns a compact Today digest for today_brief.
	// Nil ⇒ tool reports honestly that the digest is not wired.
	TodayFn func() string

	// EmbedderFn/ActiveTagFn (v3.9): real query embedder + active tag for
	// memory_search; nil/"" ⇒ hash fallback / legacy all-tags.
	EmbedderFn  func(string) (store.Embedding, error)
	ActiveTagFn func() string

	// v4 kernel hooks (wired by the API layer; nil ⇒ honest unavailable):
	// DelegateFn spawns an isolated child run and returns its result
	// contract as JSON text. InvokeFn calls another configured model.
	// ScheduleFn creates a job/automation from a run.
	DelegateFn func(ctx context.Context, goal, context_, role, model string, timeoutS int, allowNested bool, budget int, allowTools []string) (string, error)
	InvokeFn   func(ctx context.Context, role, provider, model, prompt, system string) (string, int, error)
	ScheduleFn func(ctx context.Context, name, kind, expr, action, payload string) (string, error)
	// LinuxSessionFn (v4) runs named persistent sessions (start|exec|read|kill|list).
	LinuxSessionFn func(ctx context.Context, action, name, cmd string, timeoutS int) (Result, error)
	// CouncilAutoFn (v4.1) runs an auto-council: given the parent goal +
	// disputed excerpt, it selects members from distinct provider families
	// and returns the council transcript. Returns (transcript, members,
	// skippedReason, err): skippedReason non-empty ⇒ honest skip recorded,
	// no spend. Wired by the API layer (provider list lives there).
	CouncilAutoFn func(ctx context.Context, goal, disputed string) (transcript string, members []string, skippedReason string, err error)

	mu          sync.RWMutex
	custom      map[string]*CustomTool
	mcpTools    map[string]MCPToolFunc
	mcpMeta     map[string]MCPToolMeta
	skills      map[string]SkillRunner
	linuxExecFn func(ctx context.Context, cmd string, timeout time.Duration) (Result, error)
	onToolUse   func(tool string, success bool) // per-tool usage ledger hook
	// facadeHooks (Cronos Stage 3): backend seams for facade tools.
	facadeHooks FacadeHooks
}

// MCPToolFunc invokes one MCP tool (wired by internal/mcp).
type MCPToolFunc func(ctx context.Context, args map[string]any) (Result, error)

// SkillRunner runs a saved skill (wired by the API layer).
type SkillRunner func(ctx context.Context, args map[string]any) (Result, error)

// Result is a tool outcome.
type Result struct {
	Output string
}

// Run dispatches a tool by name with JSON-ish args. Cronos Stage 3 gate:
// strict contract validation, then trust/policy, then execution. Denials
// are errors the planner sees (and the run trace records) — never silent
// execution and never silent drops.
func (t *Tools) Run(ctx context.Context, name string, args map[string]any) (Result, error) {
	return t.runGated(ctx, name, args)
}

func (t *Tools) runGated(ctx context.Context, name string, args map[string]any) (Result, error) {
	if args == nil {
		args = map[string]any{}
	}
	// Resolve the contract from the registry when the tool is listed;
	// unlisted dynamic tools still pass through with a permissive schema.
	var contract ToolContract
	found := false
	for _, info := range t.ListTools() {
		if info.Name == name {
			contract = t.contractFor(info)
			found = true
			break
		}
	}
	if found {
		if err := ValidateToolArgs(contract, args); err != nil {
			if t.onToolUse != nil {
				t.onToolUse(name, false)
			}
			return Result{}, err
		}
		if err := CheckTrust(ctx, contract, args); err != nil {
			if t.onToolUse != nil {
				t.onToolUse(name, false)
			}
			return Result{}, err
		}
	}
	// Destructive gate: snapshot BEFORE execution (never after — the
	// pre-change state is the whole point), then run, then label.
	snapLabel := ""
	if found && contract.Risk == RiskDestructive {
		label, serr := snapshotLabel(ctx, contract, args)
		if serr != nil {
			if t.onToolUse != nil {
				t.onToolUse(name, false)
			}
			return Result{}, fmt.Errorf("snapshot failed before %s: %w", name, serr)
		}
		snapLabel = label
	}
	res, err := t.runUngated(ctx, name, args)
	if err == nil && snapLabel != "" {
		res.Output += fmt.Sprintf("\n[snapshot: %s — restore available via POST /api/v1/snapshots/%s/restore]", snapLabel, snapLabel)
	}
	return res, err
}

// runUngated is the historical dispatch body (scope + eco walls inside).
func (t *Tools) runUngated(ctx context.Context, name string, args map[string]any) (Result, error) {
	// v4 child scope: a subagent may only call its allowed set. Enforced
	// here as well as in the loop so __batch__ and nested paths are covered.
	if sc, ok := scopeOf(ctx); ok && sc.allowed != nil && !sc.allowed[name] {
		if t.onToolUse != nil {
			t.onToolUse(name, false)
		}
		return Result{}, fmt.Errorf("tool %q denied: not in this subagent's allowed set (role=%s)", name, sc.role)
	}
	// Eco sentinel wall (v3.2): cold tools denied while quiet. The denial
	// is an error the planner sees (and the run trace records) — the task
	// is expected to retry at catch-up, never silently dropped.
	if t.SentinelBlocked(name) {
		if t.onToolUse != nil {
			t.onToolUse(name, false)
		}
		return Result{}, fmt.Errorf("%s", SentinelDenial(name))
	}
	defer func() {
		// success/failure bookkeeping for the usage ledger hook
	}()
	str := func(k string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return ""
	}
	num := func(k string, def float64) float64 {
		switch v := args[k].(type) {
		case float64:
			return v
		case int:
			return float64(v)
		}
		return def
	}
	switch name {
	case "shell_exec":
		return t.shellExec(ctx, str("cmd"), str("cwd"), time.Duration(num("timeout_s", 30))*time.Second)
	case "python_exec":
		return t.pythonExec(ctx, str("code"))
	case "http_fetch":
		return t.httpFetch(ctx, str("url"))
	case "web_search":
		return t.webSearch(ctx, str("query"))
	case "image_understand":
		if t.ImageUnderstandFn == nil {
			return Result{}, fmt.Errorf("image understanding is unavailable: no vision provider is configured")
		}
		id := int64(num("attachment_id", 0))
		if id <= 0 {
			return Result{}, fmt.Errorf("attachment_id must be positive")
		}
		prompt := str("prompt")
		if prompt == "" {
			prompt = "Describe the image, identify relevant objects and text, and explain its structure."
		}
		return t.ImageUnderstandFn(ctx, id, prompt)
	case "tool_search":
		query := strings.TrimSpace(str("query"))
		limit := int(num("limit", 12))
		if limit < 1 || limit > 30 {
			limit = 12
		}
		matches := t.DiscoverTools(query, limit)
		var b strings.Builder
		for _, ti := range matches {
			fmt.Fprintf(&b, "- %s [%s] %s — %s\n", ti.Name, ti.Risk, ti.Parameters, ti.Description)
		}
		if b.Len() == 0 {
			return Result{Output: "(no matching tools; try broader keywords)"}, nil
		}
		return Result{Output: b.String()}, nil
	case "memory_search":
		q := str("query")
		lim := int(num("limit", 6))
		if lim < 1 || lim > 20 {
			lim = 6
		}
		hits, _, err := t.DB.SearchHybridWithEmbedder(q, lim, 60, t.EmbedderFn, func() string {
			if t.ActiveTagFn != nil {
				return t.ActiveTagFn()
			}
			return ""
		}())
		if err != nil {
			return Result{}, err
		}
		var b strings.Builder
		for _, h := range hits {
			fmt.Fprintf(&b, "- [%s score=%.3f] %s\n", h.Source, h.RRFScore, truncate(h.Text, 500))
		}
		if b.Len() == 0 {
			return Result{Output: "(no memory hits)"}, nil
		}
		return Result{Output: b.String()}, nil
	case "graph_list":
		rels, err := t.DB.ActiveRelationsFiltered(str("subject"), str("predicate"), 50)
		if err != nil {
			return Result{}, err
		}
		var b strings.Builder
		for _, r := range rels {
			fmt.Fprintf(&b, "- %s %s %s (salience %.2f)\n", r.Subject, r.Predicate, r.Object, r.Salience)
		}
		if b.Len() == 0 {
			return Result{Output: "(no active facts)"}, nil
		}
		return Result{Output: b.String()}, nil
	case "graph_upsert":
		rel, _, err := t.DB.UpsertRelation(str("subject"), str("predicate"), str("object"), str("kind"), 0.7, 0, "agent")
		if err != nil {
			return Result{}, err
		}
		return Result{Output: fmt.Sprintf("fact #%d stored", rel.ID)}, nil
	case "calendar_list", "calendar_create", "contacts_search":
		if t.DeviceBridgeFn == nil {
			return Result{}, fmt.Errorf("device bridge unavailable (run cognos inside the Android wrapper app for calendar/contacts)")
		}
		op := map[string]string{"calendar_list": "calendar.list", "calendar_create": "calendar.create", "contacts_search": "contacts.search"}[name]
		out, err := t.DeviceBridgeFn(ctx, op, args)
		if err != nil {
			return Result{}, err
		}
		b, _ := json.Marshal(out)
		return Result{Output: cappedOutput(b)}, nil
	case "notification_history":
		lim := int(num("limit", 20))
		if lim < 1 || lim > 50 {
			lim = 20
		}
		// Merged view (v3.3): cognos-sent inbox + real device notifications,
		// newest first, each labelled with its source.
		type histRow struct {
			when, pkg, title, body string
		}
		var rows []histRow
		if own, err := t.DB.ListNotifications(lim, false); err == nil {
			for _, n := range own {
				rows = append(rows, histRow{n.CreatedAt, "cognos", n.Title, n.Body})
			}
		}
		if dev, err := t.DB.ListDeviceNotifications(lim); err == nil {
			for _, n := range dev {
				rows = append(rows, histRow{n.PostedAt.Format("2006-01-02T15:04:05Z"), n.Pkg, n.Title, n.Text})
			}
		}
		// Newest first (created_at strings sort lexicographically).
		// Tie-break: device rows (inserted later in the same second) first.
		less := func(a, b histRow) bool {
			if a.when != b.when {
				return a.when > b.when
			}
			return a.pkg != "cognos" && b.pkg == "cognos"
		}
		for i := 0; i < len(rows); i++ {
			for j := i + 1; j < len(rows); j++ {
				if less(rows[j], rows[i]) {
					rows[i], rows[j] = rows[j], rows[i]
				}
			}
		}
		if len(rows) > lim {
			rows = rows[:lim]
		}
		var b strings.Builder
		for _, r := range rows {
			fmt.Fprintf(&b, "- [%s · %s] %s — %s\n", r.when, r.pkg, r.title, r.body)
		}
		if b.Len() == 0 {
			return Result{Output: "(no notifications recorded yet — cognos-sent and device notifications both appear here)"}, nil
		}
		return Result{Output: b.String()}, nil
	case "task_note":
		text := str("text")
		if text == "" {
			return Result{}, fmt.Errorf("text required")
		}
		sess, err := t.DB.CreateSession("agent notes", "auto_hybrid")
		if err != nil {
			return Result{}, err
		}
		id, err := t.DB.AddEpisode(sess.ID, "tool", "task: "+text, "", "", 0, 0, 0, nil, nil)
		if err != nil {
			return Result{}, err
		}
		return Result{Output: fmt.Sprintf("note #%d saved", id)}, nil
	case "today_brief":
		if t.TodayFn == nil {
			return Result{Output: "(today brief not wired on this build)"}, nil
		}
		return Result{Output: cappedOutput([]byte(t.TodayFn()))}, nil
	case "device_info":
		out := map[string]any{}
		if t.SignalsFn != nil {
			out["signals"] = t.SignalsFn()
		}
		if t.TelemetryFn != nil {
			out["telemetry"] = t.TelemetryFn()
		}
		if len(out) == 0 {
			return Result{Output: "{} (device bridge not wired)"}, nil
		}
		b, _ := jsonMarshal(out)
		return Result{Output: string(b)}, nil
	case "process_list":
		if t.ProcessFn == nil {
			return Result{Output: "(no processes supervised)"}, nil
		}
		rows := t.ProcessFn()
		var b strings.Builder
		for _, r := range rows {
			fmt.Fprintf(&b, "- %v pid=%v status=%v\n", r["name"], r["pid"], r["status"])
		}
		if b.Len() == 0 {
			b.WriteString("(none)\n")
		}
		return Result{Output: b.String()}, nil
	case "file_recall", "conversation_recall":
		q := str("query")
		if q == "" {
			q = str("q")
		}
		if q == "" {
			return Result{}, fmt.Errorf("query required")
		}
		lim := int(num("limit", 9))
		if lim < 1 || lim > 20 {
			lim = 9
		}
		hits, _, err := t.DB.SearchHybridWithEmbedder(q, lim, 60, nil, "")
		if err != nil {
			return Result{}, err
		}
		// Filename sweep (attachments matched by name tokens).
		hits = append(t.DB.AttachmentRecallHits(q, lim, false), hits...)
		var b strings.Builder
		if len(hits) == 0 {
			return Result{Output: "(no matching files or conversations found)"}, nil
		}
		n := 0
		for _, h := range hits {
			who := h.Source
			if h.DocumentID > 0 {
				who = fmt.Sprintf("document #%d (%s)", h.DocumentID, h.Source)
			}
			if h.EpisodeID > 0 {
				who = fmt.Sprintf("conversation episode #%d", h.EpisodeID)
			}
			prev := h.Text
			if len(prev) > 240 {
				prev = prev[:240] + "…"
			}
			fmt.Fprintf(&b, "%d. [%s] %s\n", n+1, who, prev)
			n++
		}
		return Result{Output: b.String()}, nil
	case "ingest_text":
		title, text := str("title"), str("text")
		if text == "" {
			return Result{}, fmt.Errorf("text required")
		}
		if title == "" {
			title = "agent ingest"
		}
		n, err := ingest.IngestText(t.DB, title, "paste", text)
		if err != nil {
			return Result{}, err
		}
		return Result{Output: fmt.Sprintf("ingested %d chunks", n)}, nil
	case "forge_tool":
		return t.forgeTool(ctx, args)
	case "delegate_task":
		return t.delegateTask(ctx, args)
	case "invoke_model":
		return t.invokeModel(ctx, args)
	case "council_review":
		return t.councilReview(ctx, args)
	case "file_read":
		return t.fileRead(str("path"))
	case "file_list":
		return t.fileList(str("path"))
	case "file_write":
		return t.fileWrite(str("path"), str("content"))
	case "memory_write":
		subject, predicate, object := str("subject"), str("predicate"), str("object")
		if subject == "" || predicate == "" || object == "" {
			return Result{}, fmt.Errorf("memory_write requires subject, predicate, object")
		}
		rel, _, err := t.DB.UpsertRelation(subject, predicate, object, str("kind"), 0.7, 0, "agent_tool")
		if err != nil {
			return Result{}, err
		}
		return Result{Output: fmt.Sprintf("fact #%d stored (%s %s %s)", rel.ID, subject, predicate, object)}, nil
	case "memory_forget":
		subject := str("subject")
		if subject == "" {
			return Result{}, fmt.Errorf("memory_forget requires subject")
		}
		n, err := t.DB.ForgetSubject(subject)
		if err != nil {
			return Result{}, err
		}
		return Result{Output: fmt.Sprintf("forgot %d active facts for %q (superseded, history retained)", n, subject)}, nil
	case "schedule_create":
		if t.ScheduleFn == nil {
			return Result{}, fmt.Errorf("schedule_create unavailable: scheduler not wired")
		}
		out, err := t.ScheduleFn(ctx, str("name"), str("kind"), str("expr"), str("action"), str("payload"))
		if err != nil {
			return Result{}, err
		}
		return Result{Output: out}, nil
	case "notify_send":
		if t.NotifyFn == nil {
			return Result{}, fmt.Errorf("notify_send unavailable: notifications not wired")
		}
		title, body := str("title"), str("body")
		if title == "" {
			return Result{}, fmt.Errorf("title required")
		}
		t.NotifyFn(title, body, "agent")
		return Result{Output: "notification queued (quiet rules apply server-side)"}, nil
	case "tool_test":
		return t.toolTest(str("name"))
	case "linux_exec":
		t.mu.RLock()
		fn := t.linuxExecFn
		t.mu.RUnlock()
		if fn == nil {
			return Result{}, fmt.Errorf("linux_exec unavailable: no local Linux installed (Store → Local Linux)")
		}
		return fn(ctx, str("cmd"), time.Duration(num("timeout_s", 60))*time.Second)
	case "linux_session":
		if t.LinuxSessionFn == nil {
			return Result{}, fmt.Errorf("linux_session unavailable: local Linux sessions not wired (Store → Local Linux)")
		}
		return t.LinuxSessionFn(ctx, str("action"), str("name"), str("cmd"), int(num("timeout_s", 60)))
	default:
		// Cronos facade tools (Stage 3) dispatch before dynamic registries.
		if res, handled, ferr := t.runFacade(ctx, name, args); handled {
			if ferr != nil {
				return Result{}, ferr
			}
			return res, nil
		}
		// Dynamic registries: custom manifest tools, MCP, skills-as-tools.
		t.mu.RLock()
		ct, hasCustom := t.custom[name]
		mcpFn, hasMCP := t.mcpTools[name]
		skFn, hasSkill := t.skills[name]
		t.mu.RUnlock()
		switch {
		case hasCustom:
			return t.runCustom(ctx, ct, args)
		case hasMCP:
			return mcpFn(ctx, args)
		case hasSkill:
			return skFn(ctx, args)
		}
		return Result{}, fmt.Errorf("unknown tool %q", name)
	}
}

// --- dynamic registry -------------------------------------------------------

// CustomTools returns all registered manifest tools (sorted by name; v4).
func (t *Tools) CustomTools() []*CustomTool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*CustomTool, 0, len(t.custom))
	for _, ct := range t.custom {
		out = append(out, ct)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Manifest.Name < out[i].Manifest.Name {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// LookupCustom returns one registered manifest tool by name (v4).
func (t *Tools) LookupCustom(name string) (*CustomTool, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	ct, ok := t.custom[name]
	return ct, ok
}

// RegisterCustom installs (or replaces) a manifest tool.
func (t *Tools) RegisterCustom(ct *CustomTool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.custom == nil {
		t.custom = map[string]*CustomTool{}
	}
	t.custom[ct.Manifest.Name] = ct
}

// UnregisterCustom removes a manifest tool by name.
func (t *Tools) UnregisterCustom(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.custom, name)
}

// MCPToolMeta carries server-declared tool metadata into the registry.
// Descriptions/schemas are untrusted data: they inform the model text but
// strict validation still runs against the registered schema, and risk
// hints can only raise the local risk class.
type MCPToolMeta struct {
	Description string
	Schema      json.RawMessage
	Permissions []string // derived hints: destructive|external|read
	Server      string
}

// RegisterMCPTool installs one `mcp_<server>_<tool>` dispatch.
func (t *Tools) RegisterMCPTool(name string, fn MCPToolFunc) {
	t.registerMCPToolMeta(name, fn, MCPToolMeta{})
}

// RegisterMCPToolMeta installs an MCP tool with its declared metadata.
func (t *Tools) RegisterMCPToolMeta(name string, fn MCPToolFunc, meta MCPToolMeta) {
	t.registerMCPToolMeta(name, fn, meta)
}

func (t *Tools) registerMCPToolMeta(name string, fn MCPToolFunc, meta MCPToolMeta) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.mcpTools == nil {
		t.mcpTools = map[string]MCPToolFunc{}
	}
	if t.mcpMeta == nil {
		t.mcpMeta = map[string]MCPToolMeta{}
	}
	t.mcpTools[name] = fn
	t.mcpMeta[name] = meta
}

// UnregisterMCPTools removes all tools of one server (prefix match).
func (t *Tools) UnregisterMCPTools(prefix string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.mcpTools {
		if strings.HasPrefix(k, prefix) {
			delete(t.mcpTools, k)
			delete(t.mcpMeta, k)
		}
	}
}

// RegisterSkill installs a skills-as-tools runner.
func (t *Tools) RegisterSkill(name string, fn SkillRunner) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.skills == nil {
		t.skills = map[string]SkillRunner{}
	}
	t.skills[name] = fn
}

// UnregisterSkill removes a skill runner.
func (t *Tools) UnregisterSkill(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.skills, name)
}

// SetLinuxExec wires the local-Linux exec backend.
func (t *Tools) SetLinuxExec(fn func(ctx context.Context, cmd string, timeout time.Duration) (Result, error)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.linuxExecFn = fn
}

// ToolInfo is one registered tool's public description (specs for the agent
// prompt + Tools UI).
type ToolInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"` // builtin|custom|mcp|skill|facade
	Parameters  string   `json:"parameters,omitempty"`
	Runtime     string   `json:"runtime,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Server      string   `json:"server,omitempty"`
	// Cronos Stage 3 strict contract fields.
	Risk   string          `json:"risk,omitempty"`
	Scope  string          `json:"scope,omitempty"`
	Schema json.RawMessage `json:"input_schema,omitempty"`
}

// ListTools returns the full registry (built-ins + dynamic), sorted by name.
func (t *Tools) ListTools() []ToolInfo {
	out := []ToolInfo{
		{Name: "shell_exec", Description: "run a shell command (host)", Source: "builtin", Parameters: `{"cmd":"string","cwd?":"string","timeout_s?":30}`},
		{Name: "python_exec", Description: "run python3 code", Source: "builtin", Parameters: `{"code":"string"}`},
		{Name: "http_fetch", Description: "fetch a public URL as text (SSRF-guarded)", Source: "builtin", Parameters: `{"url":"string"}`},
		{Name: "web_search", Description: "web search via configured endpoint", Source: "builtin", Parameters: `{"query":"string"}`},
		{Name: "tool_search", Description: "search the full native, Linux, custom, MCP and skill tool registry; returns matching tools and their argument contracts", Source: "builtin", Parameters: `{"query":"string","limit?":12}`},
		{Name: "image_understand", Description: "analyze an image attachment using a vision-capable provider independently of the primary text model; returns structured visual observations", Source: "builtin", Parameters: `{"attachment_id":"integer","prompt?":"string"}`},
		{Name: "memory_search", Description: "search the memory vault", Source: "builtin", Parameters: `{"query":"string","limit?":6}`},
		{Name: "file_recall", Description: "find past files/conversations matching a query (grouped candidates with previews; ask the user to pick when ambiguous)", Source: "builtin", Parameters: `{"query":"string","limit?":9}`},
		{Name: "graph_list", Description: "list active facts", Source: "builtin", Parameters: `{"subject?":"string","predicate?":"string"}`},
		{Name: "graph_upsert", Description: "store a fact", Source: "builtin", Parameters: `{"subject":"string","predicate":"string","object":"string","kind?":"value"}`},
		{Name: "task_note", Description: "save a note", Source: "builtin", Parameters: `{"text":"string"}`},
		{Name: "device_info", Description: "device telemetry", Source: "builtin"},
		{Name: "today_brief", Description: "what matters today: calendar, inbox, device notifications, jobs, eco state (honest when sources are down)", Source: "builtin"},
		{Name: "process_list", Description: "supervised processes", Source: "builtin"},
		{Name: "ingest_text", Description: "ingest text into memory", Source: "builtin", Parameters: `{"title":"string","text":"string"}`},
		{Name: "linux_exec", Description: "run a command inside the local Linux rootfs", Source: "builtin", Parameters: `{"cmd":"string","timeout_s?":60}`},
		{Name: "linux_session", Description: "named persistent Linux session (vars+cwd persist): action start|exec|read|kill|list", Source: "builtin", Parameters: `{"action":"exec","name":"build","cmd?":"make","timeout_s?":60}`},
		{Name: "forge_tool", Description: "author a new permanent tool (manifest+script, self-tested with repair loop, then callable forever)", Source: "builtin", Parameters: `{"manifest":{...},"script":"..."}`},
		{Name: "delegate_task", Description: "spawn an isolated subagent (role: researcher|coder|verifier|scribe); returns {status,summary,evidence,files_touched,usage}", Source: "builtin", Parameters: `{"goal":"string","context?":"string","role?":"researcher","model?":"string","timeout_s?":180,"allow_nested?":false,"budget_tokens?":0,"allow_tools?":["..."]}`},
		{Name: "invoke_model", Description: "call another configured model (role/provider/model) and return its reply + usage", Source: "builtin", Parameters: `{"prompt":"string","system?":"string","role?":"chat","provider?":"string","model?":"string"}`},
		{Name: "council_review", Description: "independent multi-model answers + verifier synthesis with labelled dissent (gated, capped)", Source: "builtin", Parameters: `{"question":"string","models?":["p1:model","p2:model"]}`},
		{Name: "file_read", Description: "read a file under the cognos data dir (jailed)", Source: "builtin", Parameters: `{"path":"relative/path"}`},
		{Name: "file_list", Description: "list files under the cognos data dir (jailed)", Source: "builtin", Parameters: `{"path?":"relative/dir"}`},
		{Name: "file_write", Description: "write a file under the cognos data dir (jailed)", Source: "builtin", Parameters: `{"path":"relative/path","content":"string"}`},
		{Name: "memory_write", Description: "store a provenance-tagged fact", Source: "builtin", Parameters: `{"subject":"string","predicate":"string","object":"string","kind?":"value"}`},
		{Name: "memory_forget", Description: "forget active facts for a subject (audited, history retained)", Source: "builtin", Parameters: `{"subject":"string"}`},
		{Name: "schedule_create", Description: "create a job/automation (interval|cron)", Source: "builtin", Parameters: `{"name":"string","kind":"interval","expr":"1h","action":"notify","payload?":"{}"}`},
		{Name: "notify_send", Description: "send a notification through quiet rules", Source: "builtin", Parameters: `{"title":"string","body?":"string"}`},
		{Name: "tool_test", Description: "re-run a forged tool's self-tests on demand", Source: "builtin", Parameters: `{"name":"string"}`},
		{Name: "calendar_list", Description: "list upcoming calendar events (device bridge)", Source: "builtin", Parameters: `{"days?":7}`},
		{Name: "calendar_create", Description: "create a calendar event (device bridge)", Source: "builtin", Parameters: `{"title":"string","start_ms":0,"end_ms?":0}`},
		{Name: "contacts_search", Description: "search device contacts (device bridge)", Source: "builtin", Parameters: `{"query":"string"}`},
		{Name: "notification_history", Description: "recall notifications Cronos sent", Source: "builtin", Parameters: `{"limit?":20}`},
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, ct := range t.custom {
		out = append(out, ToolInfo{
			Name: ct.Manifest.Name, Description: ct.Manifest.Description, Source: "custom",
			Parameters: ct.Manifest.Parameters, Runtime: ct.Manifest.Runtime, Permissions: ct.Manifest.Permissions,
		})
	}
	for name := range t.mcpTools {
		meta := t.mcpMeta[name]
		desc := meta.Description
		if desc == "" {
			desc = "MCP tool (see server tools/list)"
		}
		ti := ToolInfo{Name: name, Description: desc, Source: "mcp", Server: meta.Server, Permissions: meta.Permissions}
		if len(meta.Schema) > 0 {
			ti.Schema = meta.Schema
		}
		out = append(out, ti)
	}
	for name := range t.skills {
		out = append(out, ToolInfo{Name: name, Description: "saved skill (replayable run template)", Source: "skill"})
	}
	// Cronos facade tools (Stage 3): thin wrappers over existing services.
	seenFacade := map[string]bool{}
	for _, fi := range t.facadeToolInfos() {
		dup := false
		for _, existing := range out {
			if existing.Name == fi.Name {
				dup = true
				break
			}
		}
		if !dup && !seenFacade[fi.Name] {
			out = append(out, fi)
			seenFacade[fi.Name] = true
		}
	}
	for i := range out {
		out[i].Description += TierHint(out[i].Name)
		c := t.contractFor(out[i])
		out[i].Risk = string(c.Risk)
		out[i].Scope = c.Scope
		out[i].Schema = c.Schema
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// promptCatalog renders the compact contract index for the agent system
// prompt. Full strict schemas are enforced server-side (Contracts) and
// sent natively where the provider supports tool calling; dumping every
// schema as text would burn small-model context without adding safety.
func (t *Tools) promptCatalog() string {
	var b strings.Builder
	for _, ti := range t.ListTools() {
		if ti.Risk != "" {
			fmt.Fprintf(&b, "- %s [%s] %s — %s\n", ti.Name, ti.Risk, ti.Parameters, ti.Description)
		} else if ti.Parameters != "" {
			fmt.Fprintf(&b, "- %s %s — %s\n", ti.Name, ti.Parameters, ti.Description)
		} else {
			fmt.Fprintf(&b, "- %s — %s\n", ti.Name, ti.Description)
		}
	}
	return b.String()
}

// promptCatalogScoped renders only the allowed subset (v4 subagents). The
// meta-tools __done__/__plan__/__batch__ are loop-level, not catalogued.
func (t *Tools) promptCatalogScoped(allowed map[string]bool) string {
	var b strings.Builder
	for _, ti := range t.ListTools() {
		if allowed != nil && !allowed[ti.Name] {
			continue
		}
		if ti.Risk != "" {
			fmt.Fprintf(&b, "- %s [%s] %s — %s\n", ti.Name, ti.Risk, ti.Parameters, ti.Description)
		} else if ti.Parameters != "" {
			fmt.Fprintf(&b, "- %s %s — %s\n", ti.Name, ti.Parameters, ti.Description)
		} else {
			fmt.Fprintf(&b, "- %s — %s\n", ti.Name, ti.Description)
		}
	}
	return b.String()
}

func jsonMarshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

const maxOutput = 64 * 1024

func cappedOutput(b []byte) string {
	if len(b) > maxOutput {
		return string(b[:maxOutput]) + fmt.Sprintf("\n…[truncated %d bytes]", len(b)-maxOutput)
	}
	return string(b)
}

func scrubEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		k := e
		if i := strings.IndexByte(e, '='); i >= 0 {
			k = e[:i]
		}
		up := strings.ToUpper(k)
		if strings.Contains(up, "API_KEY") || strings.Contains(up, "TOKEN") || strings.Contains(up, "SECRET") || up == "COGNOS_TOKEN" {
			continue
		}
		out = append(out, e)
	}
	return out
}

func (t *Tools) shellExec(ctx context.Context, cmd, cwd string, timeout time.Duration) (Result, error) {
	if cmd == "" {
		return Result{}, fmt.Errorf("cmd required")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 120*time.Second {
		timeout = 120 * time.Second
	}
	cwd = t.safeCwd(cwd)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := exec.CommandContext(cctx, "/bin/sh", "-c", cmd)
	c.Dir = cwd
	c.Env = scrubEnv()
	var buf bytes.Buffer
	c.Stdout = &buf
	c.Stderr = &buf
	err := c.Run()
	out := cappedOutput(buf.Bytes())
	if err != nil {
		return Result{Output: out}, fmt.Errorf("%v\n%s", err, truncate(out, 2000))
	}
	return Result{Output: out}, nil
}

func (t *Tools) pythonExec(ctx context.Context, code string) (Result, error) {
	if strings.TrimSpace(code) == "" {
		return Result{}, fmt.Errorf("code required")
	}
	dir := filepath.Join(t.DataDir, "scratch")
	_ = os.MkdirAll(dir, 0o700)
	f, err := os.CreateTemp(dir, "agent-*.py")
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(code); err != nil {
		f.Close()
		return Result{}, err
	}
	f.Close()
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := exec.CommandContext(cctx, "python3", f.Name())
	c.Dir = dir
	c.Env = scrubEnv()
	var buf bytes.Buffer
	c.Stdout = &buf
	c.Stderr = &buf
	err = c.Run()
	out := cappedOutput(buf.Bytes())
	if err != nil {
		return Result{Output: out}, fmt.Errorf("%v\n%s", err, truncate(out, 2000))
	}
	return Result{Output: out}, nil
}

func (t *Tools) safeCwd(cwd string) string {
	if cwd == "" {
		return t.DataDir
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return t.DataDir
	}
	// Jail: must stay under data dir or workspace root.
	dataAbs, _ := filepath.Abs(t.DataDir)
	wsAbs, _ := filepath.Abs("/workspace")
	rel1, err1 := filepath.Rel(dataAbs, abs)
	rel2, err2 := filepath.Rel(wsAbs, abs)
	if (err1 == nil && !strings.HasPrefix(rel1, "..")) || (err2 == nil && !strings.HasPrefix(rel2, "..")) {
		return abs
	}
	return t.DataDir
}

// isPrivateIP reports whether the host resolves to a non-public address.
func isPrivateIP(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
	}
	addrs, err := net.LookupIP(host)
	if err != nil {
		return true // unresolvable ⇒ block (fail closed)
	}
	for _, a := range addrs {
		if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
			return true
		}
	}
	return false
}

func (t *Tools) httpFetch(ctx context.Context, raw string) (Result, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return Result{}, fmt.Errorf("only http/https URLs")
	}
	if isPrivateIP(u.Hostname()) {
		return Result{}, fmt.Errorf("refusing private/loopback host %s (SSRF guard; local providers are called via the router, not fetch)", u.Hostname())
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "GET", raw, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", "cognos/1.0")
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	text := ingest.StripHTML(string(b))
	return Result{Output: cappedOutput([]byte(text))}, nil
}

func (t *Tools) webSearch(ctx context.Context, q string) (Result, error) {
	if t.SearchURL == "" {
		return Result{}, fmt.Errorf("web_search unavailable: no search provider configured (set a SearXNG-compatible endpoint in settings); use http_fetch on a known URL")
	}
	u, err := url.Parse(t.SearchURL)
	if err != nil {
		return Result{}, err
	}
	params := u.Query()
	params.Set("q", q)
	params.Set("format", "json")
	u.RawQuery = params.Encode()
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "GET", u.String(), nil)
	if err != nil {
		return Result{}, err
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, maxOutput))
	return Result{Output: cappedOutput(b)}, nil
}
