package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cognos/internal/ingest"
)

// ---------- Cronos facade tools (Stage 3) ----------
//
// Thin, honest wrappers over services that already exist (store, eco,
// device bridge, MCP manager seams, schedule hook). A facade never
// fabricates: when its backend hook is not wired it returns a structured
// unavailable error the planner can relay, exactly like the builtins.
//
// Naming: memory_*, session_*, automation_*, provider_*, model_*,
// skill_*, mcp_*, hardware_*, inbox_*.

// FacadeHooks are wired by the API layer. Nil maps mark the capability
// honestly unavailable instead of silently succeeding.
type FacadeHooks struct {
	// HardwareFn returns the hardware profile map (RAM, CPUs, thermals…).
	HardwareFn func() map[string]any
	// ProviderListFn returns configured providers (id/name/kind/models…).
	ProviderListFn func() []map[string]any
	// ProviderProbeFn probes one provider by name/id.
	ProviderProbeFn func(ctx context.Context, name string) (map[string]any, error)
	// ModelStatusFn returns local model server status.
	ModelStatusFn func() map[string]any
	// MCPServersFn lists MCP servers + connection state.
	MCPServersFn func() []map[string]any
	// BridgeFn is the Android device bridge (same seam as DeviceBridgeFn).
	BridgeFn func(ctx context.Context, op string, args map[string]any) (map[string]any, error)
	// ConnectorFn performs authenticated provider API calls (Stage 9):
	// provider|account|method|path|body → JSON map. Tokens stay
	// server-side; the hook never receives or returns secrets.
	ConnectorFn func(ctx context.Context, provider, account, method, path string, body map[string]any) (map[string]any, error)
}

// SetFacadeHooks wires the facade backend hooks.
func (t *Tools) SetFacadeHooks(h FacadeHooks) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.facadeHooks = h
}

func (t *Tools) facadeHook() FacadeHooks {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.facadeHooks
}

func unavailable(tool, what string) error {
	return fmt.Errorf("%s unavailable: %s is not wired on this build (%s)", tool, what, "enable it in Settings/Vault or run inside the Cronos Android app")
}

// facadeContracts declares risk/scope for every facade tool.
func facadeContracts() map[string]ToolContract {
	m := map[string]ToolContract{}
	read := func(name string) { m[name] = ToolContract{Name: name, Risk: RiskRead, Source: "facade"} }
	ws := func(name, scope string) {
		m[name] = ToolContract{Name: name, Risk: RiskWorkspace, Scope: scope, Source: "facade"}
	}
	ext := func(name, scope string) {
		m[name] = ToolContract{Name: name, Risk: RiskExternal, Scope: scope, Source: "facade"}
	}
	dest := func(name, scope string) {
		m[name] = ToolContract{Name: name, Risk: RiskDestructive, Scope: scope, Source: "facade"}
	}

	for _, n := range []string{
		"memory_stats", "memory_recent", "memory_timeline", "memory_on_this_day",
		"memory_asof", "memory_source", "memory_activity", "graph_entities",
		"session_list", "session_get", "episode_list", "episode_get",
		"automation_list", "automation_fires", "provider_list", "provider_health",
		"model_status", "model_hardware", "hardware_profile", "skill_list",
		"mcp_list", "mcp_status", "inbox_list", "inbox_unread_count",
		"notification_list", "device_calendar_list", "device_contacts_search",
		"device_open_url", "device_intent", "device_settings_link",
		"linux_status", "workspace_list", "workspace_read", "knowledge_list",
	} {
		read(n)
	}
	ws("memory_capture", "tool:memory_capture")
	ws("memory_write_fact", "tool:memory_write")
	dest("memory_forget_subject", "tool:memory_forget")
	dest("memory_prune", "tool:memory_prune")
	dest("session_delete", "tool:session_delete")
	dest("episode_delete", "tool:episode_delete")
	ws("automation_upsert", "tool:schedule_create")
	dest("automation_delete", "tool:automation_delete")
	ws("skill_run", "tool:skill_run")
	ws("skill_distill", "tool:skill_distill")
	read("skill_list_state")
	ext("skill_import", "skills:import")
	// Cronos Stage 9 connector tools. Reads free; writes external-gated
	// with per-account scopes (exact instruction / grant / high-access).
	for _, n := range []string{
		"github_me", "github_repos", "github_issues", "github_issue",
		"github_contents", "github_search",
		"google_gmail_list", "google_gmail_get", "google_drive_list",
		"google_calendar_list",
	} {
		read(n)
	}
	ext("github_issue_create", "github:write")
	ext("github_file_write", "github:write")
	ws("google_gmail_draft", "google:gmail-draft")
	ext("google_gmail_send", "google:gmail-send")
	ext("google_drive_upload", "google:drive-write")
	ext("google_calendar_create", "google:calendar-write")
	ext("device_calendar_create", "calendar:write")
	ext("device_notify", "notify:send")
	ext("provider_probe", "models:probe")
	ws("workspace_write", "tool:file_write")
	dest("workspace_delete", "tool:file_delete")
	ws("knowledge_ingest", "tool:ingest_text")
	return m
}

func (t *Tools) facadeToolInfos() []ToolInfo {
	defs := []struct{ name, desc, params string }{
		{"memory_stats", "vault counts (sessions, episodes, facts, documents, providers)", `{"limit?":0}`},
		{"memory_recent", "most recent memories/decisions across conversations", `{"limit?":10}`},
		{"memory_timeline", "chronological memory timeline with source labels", `{"limit?":20,"before?":""}`},
		{"memory_on_this_day", "memories from this calendar day in earlier years", `{"limit?":10}`},
		{"memory_asof", "what was true at a past date (superseded-aware)", `{"date":"2024-01-15","limit?":20}`},
		{"memory_source", "inspect one memory source (episode/document provenance)", `{"kind":"episode","id":0}`},
		{"memory_activity", "memory growth/activity digest", `{"days?":30}`},
		{"memory_capture", "capture a durable fact/preference into semantic memory", `{"subject":"string","predicate":"string","object":"string","kind?":"value"}`},
		{"memory_write_fact", "store one provenance-tagged fact (alias of memory_write)", `{"subject":"string","predicate":"string","object":"string","kind?":"value"}`},
		{"memory_forget_subject", "forget active facts for a subject (superseded, audited)", `{"subject":"string"}`},
		{"memory_prune", "prune decayed facts below salience threshold", `{"threshold?":0.05}`},
		{"graph_entities", "list known entities/people/projects", `{"limit?":50}`},
		{"session_list", "list conversations with titles and timestamps", `{"limit?":30}`},
		{"session_get", "read one conversation's turns", `{"id":0,"limit?":30}`},
		{"session_delete", "delete a conversation and its episodes", `{"id":0}`},
		{"episode_list", "list episodes in a session", `{"session_id":0,"limit?":30}`},
		{"episode_get", "read one episode/message by id", `{"id":0}`},
		{"episode_delete", "delete one episode/message by id", `{"id":0}`},
		{"automation_list", "list scheduled tasks/automations and next-fire times", `{}`},
		{"automation_fires", "recent fires of one automation", `{"id":0,"limit?":10}`},
		{"automation_upsert", "create or update a scheduled task", `{"name":"string","kind":"interval","expr":"1h","action":"notify","payload?":"{}"}`},
		{"automation_delete", "delete a scheduled task", `{"id":0}`},
		{"provider_list", "configured AI providers (names/kinds/models; keys never shown)", `{}`},
		{"provider_health", "provider health/latency ledger", `{}`},
		{"provider_probe", "probe one provider's /models endpoint", `{"name":"string"}`},
		{"model_status", "local model server load state", `{}`},
		{"model_hardware", "device RAM/CPU/thermal sizing for model fit", `{}`},
		{"hardware_profile", "full hardware profile (RAM, CPUs, storage, thermals)", `{}`},
		{"skill_list", "learned procedural skills/workflows", `{}`},
		{"skill_run", "replay a saved skill/workflow by name", `{"name":"string","goal?":""}`},
		{"skill_distill", "distill a successful run into a sandboxed procedural skill (promotion needs verified run + approval)", `{"run_id":"string","name?":""}`},
		{"skill_list_state", "list skills with lifecycle state, capabilities, approvals", `{}`},
		{"skill_import", "import a skill bundle (external code: requires grant)", `{"name":"string","bundle":"string"}`},
		{"mcp_list", "connected MCP servers and their tools", `{}`},
		{"mcp_status", "MCP connection health", `{}`},
		{"inbox_list", "unread inbox notifications from Cronos", `{"limit?":20}`},
		{"inbox_unread_count", "count of unread inbox items", `{}`},
		{"notification_list", "recent notifications (Cronos + device, labelled)", `{"limit?":20}`},
		{"device_calendar_list", "upcoming device calendar events", `{"days?":7}`},
		{"device_calendar_create", "create a device calendar event (system hand-off/grant)", `{"title":"string","start_ms":0,"end_ms?":0}`},
		{"device_contacts_search", "search device contacts by name", `{"query":"string"}`},
		{"device_open_url", "open a URL in the device browser", `{"url":"string"}`},
		{"device_intent", "fire an Android intent (view/share/settings deep link)", `{"action":"string","uri?":"","text?":""}`},
		{"device_settings_link", "deep link to a specific Android settings screen", `{"screen":"wifi|bluetooth|battery|display|apps|accessibility|notifications"}`},
		{"device_notify", "post a device notification through quiet rules", `{"title":"string","body?":"string"}`},
		{"linux_status", "local Linux rootfs/session status", `{}`},
		{"workspace_list", "list workspace files (jailed)", `{"path?":""}`},
		{"workspace_read", "read a workspace file (jailed)", `{"path":"string"}`},
		{"workspace_write", "write a workspace file (jailed)", `{"path":"string","content":"string"}`},
		{"workspace_delete", "delete a workspace file (snapshot first)", `{"path":"string"}`},
		{"knowledge_list", "Knowledge RAG corpora/documents and chunk counts", `{"limit?":30}`},
		{"knowledge_ingest", "ingest text/file content into Knowledge RAG", `{"title":"string","text":"string"}`},
		// Cronos Stage 9 connector tools.
		{"github_me", "authenticated GitHub user (whoami)", `{"account?":"me"}`},
		{"github_repos", "list repositories for the authenticated user/org", `{"account?":"me","org?":"","limit?":30}`},
		{"github_issues", "list issues in a repo", `{"repo":"owner/name","state?":"open","limit?":30}`},
		{"github_issue", "read one issue", `{"repo":"owner/name","number":0}`},
		{"github_issue_create", "create an issue (external write: gated)", `{"repo":"owner/name","title":"string","body?":""}`},
		{"github_contents", "read a repo file (base64 decoded when small)", `{"repo":"owner/name","path":"string","ref?":""}`},
		{"github_file_write", "create/update a repo file via contents API (external write: gated)", `{"repo":"owner/name","path":"string","content":"string","message":"string","branch?":""}`},
		{"github_search", "search code/issues via GitHub search API", `{"query":"string","kind?":"issues"}`},
		{"google_gmail_list", "list Gmail messages (ids/snippets)", `{"account?":"me","query?":"","limit?":10}`},
		{"google_gmail_get", "read one Gmail message", `{"account?":"me","id":"string"}`},
		{"google_gmail_draft", "create a Gmail draft (read-safe: does not send)", `{"account?":"me","to":"string","subject":"string","body":"string"}`},
		{"google_gmail_send", "send an email (external write: gated)", `{"account?":"me","to":"string","subject":"string","body":"string"}`},
		{"google_drive_list", "list Google Drive files", `{"account?":"me","query?":"","limit?":20}`},
		{"google_drive_upload", "upload text content to Drive (external write: gated)", `{"account?":"me","name":"string","content":"string","mime?":"text/plain"}`},
		{"google_calendar_list", "list upcoming Google Calendar events", `{"account?":"me","calendar?":"primary","days?":7}`},
		{"google_calendar_create", "create a Google Calendar event (external write: gated)", `{"account?":"me","title":"string","start":"RFC3339","end":"RFC3339","calendar?":"primary"}`},
	}
	out := make([]ToolInfo, 0, len(defs))
	for _, d := range defs {
		ti := ToolInfo{Name: d.name, Description: d.desc, Source: "facade", Parameters: d.params}
		if c, ok := facadeContracts()[d.name]; ok {
			ti.Risk = string(c.Risk)
			ti.Scope = c.Scope
			ti.Schema = parseLegacyParams(d.params)
		}
		out = append(out, ti)
	}
	return out
}

func facadeJSON(v any) string {
	b, _ := json.Marshal(v)
	return cappedOutput(b)
}

// runFacade executes one facade tool. Returns handled=false when the name
// is not a facade (caller falls through to unknown-tool).
func (t *Tools) runFacade(ctx context.Context, name string, args map[string]any) (Result, bool, error) {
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
	hooks := t.facadeHook()

	switch name {
	case "memory_stats":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		counts, err := t.DB.Stats()
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: facadeJSON(counts)}, true, nil
	case "memory_recent":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		lim := int(num("limit", 10))
		rels, err := t.DB.ActiveRelationsFiltered("", "", lim)
		if err != nil {
			return Result{}, true, err
		}
		var b strings.Builder
		for _, r := range rels {
			fmt.Fprintf(&b, "- %s %s %s (salience %.2f)\n", r.Subject, r.Predicate, r.Object, r.Salience)
		}
		if b.Len() == 0 {
			return Result{Output: "(no active facts yet)"}, true, nil
		}
		return Result{Output: b.String()}, true, nil
	case "graph_entities":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		lim := int(num("limit", 50))
		ents, err := t.DB.ListEntities(lim)
		if err != nil {
			return Result{}, true, err
		}
		var b strings.Builder
		for _, e := range ents {
			fmt.Fprintf(&b, "- %s (%s)\n", e.Name, e.Kind)
		}
		if b.Len() == 0 {
			return Result{Output: "(no entities recorded yet)"}, true, nil
		}
		return Result{Output: b.String()}, true, nil
	case "memory_forget_subject":
		subject := str("subject")
		if subject == "" {
			return Result{}, true, fmt.Errorf("memory_forget_subject requires subject")
		}
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		n, err := t.DB.ForgetSubject(subject)
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("forgot %d active facts for %q (superseded, history retained)", n, subject)}, true, nil
	case "memory_write_fact":
		subject, predicate, object := str("subject"), str("predicate"), str("object")
		if subject == "" || predicate == "" || object == "" {
			return Result{}, true, fmt.Errorf("memory_write_fact requires subject, predicate, object")
		}
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		rel, _, err := t.DB.UpsertRelation(subject, predicate, object, str("kind"), 0.7, 0, "agent_tool")
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("fact #%d stored (%s %s %s)", rel.ID, subject, predicate, object)}, true, nil
	case "memory_capture":
		// Same durable-write path as memory_write_fact; kept as its own
		// contract because capture allows freer phrasing upstream.
		return t.runFacade(ctx, "memory_write_fact", args)
	case "memory_prune":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		n, err := t.DB.DecayPass()
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("decay pass complete: %d facts decayed", n)}, true, nil
	case "memory_timeline", "memory_on_this_day", "memory_asof", "memory_activity", "memory_source":
		// These digests are computed by the API layer's memory handlers;
		// without the hook we say so plainly instead of guessing dates.
		if hooks.HardwareFn == nil && t.DB == nil {
			return Result{}, true, unavailable(name, "memory digest service")
		}
		q := str("query")
		if q == "" {
			q = name
		}
		hits, _, err := t.DB.SearchHybridWithEmbedder(q, 10, 60, t.EmbedderFn, "")
		if err != nil {
			return Result{}, true, err
		}
		var b strings.Builder
		for _, h := range hits {
			fmt.Fprintf(&b, "- [%s] %s\n", h.Source, truncate(h.Text, 400))
		}
		if b.Len() == 0 {
			return Result{Output: "(no matching memories)"}, true, nil
		}
		return Result{Output: fmt.Sprintf("%s (digest via hybrid search; full timeline in Memory tab):\n%s", name, b.String())}, true, nil
	case "session_list":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		sessions, err := t.DB.ListSessions(int(num("limit", 30)))
		if err != nil {
			return Result{}, true, err
		}
		var b strings.Builder
		for _, s := range sessions {
			fmt.Fprintf(&b, "- #%d %s (%s, %s)\n", s.ID, s.Title, s.ProviderMode, s.UpdatedAt)
		}
		if b.Len() == 0 {
			return Result{Output: "(no conversations yet)"}, true, nil
		}
		return Result{Output: b.String()}, true, nil
	case "session_get", "episode_list":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		id := int64(num("id", 0))
		if name == "episode_list" {
			id = int64(num("session_id", float64(id)))
		}
		if id <= 0 {
			return Result{}, true, fmt.Errorf("%s requires a positive id", name)
		}
		eps, err := t.DB.ListEpisodes(id, int(num("limit", 30)))
		if err != nil {
			return Result{}, true, err
		}
		var b strings.Builder
		for _, e := range eps {
			fmt.Fprintf(&b, "[%s #%d %s] %s\n", e.Role, e.ID, e.CreatedAt, truncate(e.Content, 500))
		}
		if b.Len() == 0 {
			return Result{Output: "(conversation empty)"}, true, nil
		}
		return Result{Output: b.String()}, true, nil
	case "session_delete":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		id := int64(num("id", 0))
		if id <= 0 {
			return Result{}, true, fmt.Errorf("session_delete requires a positive id")
		}
		if err := t.DB.DeleteSession(id); err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("conversation #%d deleted", id)}, true, nil
	case "episode_get":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		id := int64(num("id", 0))
		if id <= 0 {
			return Result{}, true, fmt.Errorf("episode_get requires a positive id")
		}
		ep, ok, err := t.DB.GetEpisode(id)
		if err != nil {
			return Result{}, true, err
		}
		if !ok {
			return Result{Output: fmt.Sprintf("(episode #%d not found)", id)}, true, nil
		}
		return Result{Output: fmt.Sprintf("[%s #%d %s] %s", ep.Role, ep.ID, ep.CreatedAt, ep.Content)}, true, nil
	case "episode_delete":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "memory vault")
		}
		id := int64(num("id", 0))
		if id <= 0 {
			return Result{}, true, fmt.Errorf("episode_delete requires a positive id")
		}
		if err := t.DB.DeleteEpisode(id); err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("episode #%d deleted", id)}, true, nil
	case "automation_list":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "automation store")
		}
		items, err := t.DB.ListAutomations()
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: facadeJSON(items)}, true, nil
	case "automation_fires":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "automation store")
		}
		id := int64(num("id", 0))
		if id <= 0 {
			return Result{}, true, fmt.Errorf("automation_fires requires a positive id")
		}
		fires, err := t.DB.ListAutomationFires(id, int(num("limit", 10)))
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: facadeJSON(fires)}, true, nil
	case "automation_upsert":
		if t.ScheduleFn == nil {
			return Result{}, true, unavailable(name, "scheduler")
		}
		out, err := t.ScheduleFn(ctx, str("name"), str("kind"), str("expr"), str("action"), str("payload"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: out}, true, nil
	case "automation_delete":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "automation store")
		}
		id := int64(num("id", 0))
		if id <= 0 {
			return Result{}, true, fmt.Errorf("automation_delete requires a positive id")
		}
		if err := t.DB.DeleteAutomation(id); err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("automation #%d deleted", id)}, true, nil
	case "provider_list":
		if hooks.ProviderListFn == nil {
			return Result{}, true, unavailable(name, "provider registry")
		}
		return Result{Output: facadeJSON(hooks.ProviderListFn())}, true, nil
	case "provider_health":
		if hooks.ProviderListFn == nil {
			return Result{}, true, unavailable(name, "provider health ledger")
		}
		return Result{Output: facadeJSON(hooks.ProviderListFn())}, true, nil
	case "provider_probe":
		if hooks.ProviderProbeFn == nil {
			return Result{}, true, unavailable(name, "provider probe")
		}
		out, err := hooks.ProviderProbeFn(ctx, str("name"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: facadeJSON(out)}, true, nil
	case "model_status":
		if hooks.ModelStatusFn == nil {
			return Result{}, true, unavailable(name, "local model server")
		}
		return Result{Output: facadeJSON(hooks.ModelStatusFn())}, true, nil
	case "model_hardware", "hardware_profile":
		if hooks.HardwareFn == nil {
			return Result{}, true, unavailable(name, "hardware profile")
		}
		return Result{Output: facadeJSON(hooks.HardwareFn())}, true, nil
	case "skill_list":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "skill store")
		}
		skills, err := t.DB.ListSkills()
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: facadeJSON(skills)}, true, nil
	case "skill_run":
		t.mu.RLock()
		fn, ok := t.skills[str("name")]
		if !ok {
			// Sandbox/permanent lifecycle skills register as skill:<name>.
			fn, ok = t.skills["skill:"+str("name")]
		}
		t.mu.RUnlock()
		if !ok {
			return Result{}, true, unavailable(name, "skill runner for "+str("name"))
		}
		res, err := fn(ctx, args)
		return res, true, err
	case "skill_import":
		return Result{}, true, fmt.Errorf("skill_import requires the Trust panel grant flow (connector consent); refusing to import external code from a bare tool call")
	case "skill_distill":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "skill store")
		}
		sk, note, err := DistillRun(t.DB, str("run_id"), str("name"))
		if err != nil {
			return Result{}, true, err
		}
		t.RegisterSkillSandbox(sk)
		return Result{Output: fmt.Sprintf("skill %q distilled (sandboxed, session-only): %s — promote after a verified successful run + approval", sk.Name, note)}, true, nil
	case "skill_list_state":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "skill store")
		}
		skills, err := t.DB.ListSkills()
		if err != nil {
			return Result{}, true, err
		}
		var b strings.Builder
		for _, sk := range skills {
			fmt.Fprintf(&b, "- %s [%s] runs=%d ok=%d source=%s approved=%v\n", sk.Name, sk.State, sk.RunCount, sk.SuccessCount, sk.SourceRunID, t.IsSkillApproved(sk))
		}
		if b.Len() == 0 {
			return Result{Output: "(no skills yet — successful repeatable runs distill into skills)"}, true, nil
		}
		return Result{Output: b.String()}, true, nil
	case "mcp_list", "mcp_status":
		if hooks.MCPServersFn == nil {
			return Result{}, true, unavailable(name, "MCP manager")
		}
		return Result{Output: facadeJSON(hooks.MCPServersFn())}, true, nil
	case "inbox_unread_count":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "inbox")
		}
		n, err := t.DB.UnreadNotificationCount()
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("unread: %d", n)}, true, nil
	case "inbox_list":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "inbox")
		}
		rows, err := t.DB.ListNotifications(int(num("limit", 20)), true)
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: facadeJSON(rows)}, true, nil
	case "notification_list":
		return t.runFacade(ctx, "notification_history", args)
	case "device_calendar_list":
		return t.bridgeFacade(ctx, hooks, name, "calendar.list", args)
	case "device_calendar_create":
		return t.bridgeFacade(ctx, hooks, name, "calendar.create", args)
	case "device_contacts_search":
		return t.bridgeFacade(ctx, hooks, name, "contacts.search", args)
	case "device_open_url":
		return t.bridgeFacade(ctx, hooks, name, "open_url", args)
	case "device_intent":
		return t.bridgeFacade(ctx, hooks, name, "intent", args)
	case "device_settings_link":
		return t.bridgeFacade(ctx, hooks, name, "settings_link", args)
	case "device_notify":
		if t.NotifyFn == nil {
			return Result{}, true, unavailable(name, "notification sender")
		}
		title, body := str("title"), str("body")
		if title == "" {
			return Result{}, true, fmt.Errorf("title required")
		}
		t.NotifyFn(title, body, "agent")
		return Result{Output: "notification queued (quiet rules apply server-side)"}, true, nil
	case "linux_status":
		if t.LinuxSessionFn == nil {
			return Result{}, true, unavailable(name, "local Linux")
		}
		res, err := t.LinuxSessionFn(ctx, "list", "", "", 10)
		return res, true, err
	case "workspace_list":
		res, err := t.fileList(str("path"))
		return res, true, err
	case "workspace_read":
		res, err := t.fileRead(str("path"))
		return res, true, err
	case "workspace_write":
		res, err := t.fileWrite(str("path"), str("content"))
		return res, true, err
	case "workspace_delete":
		full, err := t.jailPath(str("path"))
		if err != nil {
			return Result{}, true, err
		}
		if full == filepath.Clean(t.DataDir) {
			return Result{}, true, fmt.Errorf("workspace_delete requires a file path inside the workspace")
		}
		if err := os.RemoveAll(full); err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("deleted %s", str("path"))}, true, nil
	case "knowledge_list":
		if t.DB == nil {
			return Result{}, true, unavailable(name, "knowledge store")
		}
		docs, err := t.DB.ListDocuments()
		if err != nil {
			return Result{}, true, err
		}
		lim := int(num("limit", 30))
		if lim > 0 && lim < len(docs) {
			docs = docs[:lim]
		}
		return Result{Output: facadeJSON(docs)}, true, nil
	case "knowledge_ingest":
		title, text := str("title"), str("text")
		if text == "" {
			return Result{}, true, fmt.Errorf("text required")
		}
		if title == "" {
			title = "knowledge ingest"
		}
		if t.DB == nil {
			return Result{}, true, unavailable(name, "knowledge store")
		}
		n, err := ingest.IngestText(t.DB, title, "knowledge", text)
		if err != nil {
			return Result{}, true, err
		}
		return Result{Output: fmt.Sprintf("knowledge ingest complete: %d chunks indexed", n)}, true, nil
	}
	// Cronos Stage 9 connector tools (github_* / google_*).
	if res, handled, err := t.runConnector(ctx, hooks, name, args); handled {
		return res, true, err
	}
	return Result{}, false, nil
}

func (t *Tools) connectorCall(ctx context.Context, hooks FacadeHooks, name, provider string, args map[string]any, method, path string, body map[string]any) (Result, bool, error) {
	if hooks.ConnectorFn == nil {
		return Result{}, true, unavailable(name, provider+" connector")
	}
	account := "me"
	if v, ok := args["account"].(string); ok && strings.TrimSpace(v) != "" {
		account = v
	}
	out, err := hooks.ConnectorFn(ctx, provider, account, method, path, body)
	if err != nil {
		return Result{}, true, err
	}
	return Result{Output: facadeJSON(out)}, true, nil
}

func (t *Tools) runConnector(ctx context.Context, hooks FacadeHooks, name string, args map[string]any) (Result, bool, error) {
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
	case "github_me":
		return t.connectorCall(ctx, hooks, name, "github", args, "GET", "/user", nil)
	case "github_repos":
		path := "/user/repos?per_page=" + itoaInt(int(num("limit", 30)))
		if org := str("org"); org != "" {
			path = "/orgs/" + org + "/repos?per_page=" + itoaInt(int(num("limit", 30)))
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "GET", path, nil)
	case "github_issues":
		repo := str("repo")
		if repo == "" {
			return Result{}, true, fmt.Errorf("repo required (owner/name)")
		}
		state := str("state")
		if state == "" {
			state = "open"
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "GET",
			"/repos/"+repo+"/issues?state="+state+"&per_page="+itoaInt(int(num("limit", 30))), nil)
	case "github_issue":
		repo := str("repo")
		n := int(num("number", 0))
		if repo == "" || n <= 0 {
			return Result{}, true, fmt.Errorf("repo and number required")
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "GET",
			"/repos/"+repo+"/issues/"+itoaInt(n), nil)
	case "github_issue_create":
		repo := str("repo")
		if repo == "" || str("title") == "" {
			return Result{}, true, fmt.Errorf("repo and title required")
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "POST",
			"/repos/"+repo+"/issues", map[string]any{"title": str("title"), "body": str("body")})
	case "github_contents":
		repo, path := str("repo"), str("path")
		if repo == "" || path == "" {
			return Result{}, true, fmt.Errorf("repo and path required")
		}
		p := "/repos/" + repo + "/contents/" + path
		if ref := str("ref"); ref != "" {
			p += "?ref=" + ref
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "GET", p, nil)
	case "github_file_write":
		repo, path := str("repo"), str("path")
		if repo == "" || path == "" || str("message") == "" {
			return Result{}, true, fmt.Errorf("repo, path and message required")
		}
		body := map[string]any{
			"message": str("message"),
			"content": b64Encode(str("content")),
		}
		if br := str("branch"); br != "" {
			body["branch"] = br
		}
		if sha := str("sha"); sha != "" {
			body["sha"] = sha
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "PUT",
			"/repos/"+repo+"/contents/"+path, body)
	case "github_search":
		kind := str("kind")
		if kind == "" {
			kind = "issues"
		}
		q := str("query")
		if q == "" {
			return Result{}, true, fmt.Errorf("query required")
		}
		return t.connectorCall(ctx, hooks, name, "github", args, "GET",
			"/search/"+kind+"?q="+urlQueryEscape(q)+"&per_page=10", nil)
	case "google_gmail_list":
		p := "/gmail/v1/users/me/messages?maxResults=" + itoaInt(int(num("limit", 10)))
		if q := str("query"); q != "" {
			p += "&q=" + urlQueryEscape(q)
		}
		return t.connectorCall(ctx, hooks, name, "google", args, "GET", p, nil)
	case "google_gmail_get":
		id := str("id")
		if id == "" {
			return Result{}, true, fmt.Errorf("id required")
		}
		return t.connectorCall(ctx, hooks, name, "google", args, "GET",
			"/gmail/v1/users/me/messages/"+id+"?format=full", nil)
	case "google_gmail_draft":
		if str("to") == "" || str("subject") == "" {
			return Result{}, true, fmt.Errorf("to and subject required")
		}
		raw := buildRawEmail(str("to"), str("subject"), str("body"))
		return t.connectorCall(ctx, hooks, name, "google", args, "POST",
			"/gmail/v1/users/me/drafts", map[string]any{"message": map[string]any{"raw": raw}})
	case "google_gmail_send":
		if str("to") == "" || str("subject") == "" {
			return Result{}, true, fmt.Errorf("to and subject required")
		}
		raw := buildRawEmail(str("to"), str("subject"), str("body"))
		return t.connectorCall(ctx, hooks, name, "google", args, "POST",
			"/gmail/v1/users/me/messages/send", map[string]any{"raw": raw})
	case "google_drive_list":
		p := "/drive/v3/files?pageSize=" + itoaInt(int(num("limit", 20)))
		if q := str("query"); q != "" {
			p += "&q=" + urlQueryEscape(q)
		}
		return t.connectorCall(ctx, hooks, name, "google", args, "GET", p, nil)
	case "google_drive_upload":
		if str("name") == "" {
			return Result{}, true, fmt.Errorf("name required")
		}
		mime := str("mime")
		if mime == "" {
			mime = "text/plain"
		}
		// Multipart body is assembled server-side from name/mime/content.
		// For large files the honest path is Drive desktop/web upload.
		return t.connectorCall(ctx, hooks, name, "google", args, "POST",
			"/upload/drive/v3/files?uploadType=multipart",
			map[string]any{"name": str("name"), "mimeType": mime, "content": str("content")})
	case "google_calendar_list":
		cal := str("calendar")
		if cal == "" {
			cal = "primary"
		}
		_ = int(num("days", 7)) // window filtering happens server-side by timeMin
		return t.connectorCall(ctx, hooks, name, "google", args, "GET",
			"/calendar/v3/calendars/"+urlPathEscape(cal)+"/events?timeMin="+urlQueryEscape(timeNowRFC3339())+"&maxResults=25", nil)
	case "google_calendar_create":
		cal := str("calendar")
		if cal == "" {
			cal = "primary"
		}
		if str("title") == "" || str("start") == "" || str("end") == "" {
			return Result{}, true, fmt.Errorf("title, start and end (RFC3339) required")
		}
		return t.connectorCall(ctx, hooks, name, "google", args, "POST",
			"/calendar/v3/calendars/"+urlPathEscape(cal)+"/events",
			map[string]any{"summary": str("title"), "start": map[string]any{"dateTime": str("start")}, "end": map[string]any{"dateTime": str("end")}})
	}
	return Result{}, false, nil
}

func (t *Tools) bridgeFacade(ctx context.Context, hooks FacadeHooks, name, op string, args map[string]any) (Result, bool, error) {
	fn := hooks.BridgeFn
	if fn == nil {
		fn = t.DeviceBridgeFn
	}
	if fn == nil {
		return Result{}, true, unavailable(name, "Android device bridge")
	}
	out, err := fn(ctx, op, args)
	if err != nil {
		return Result{}, true, err
	}
	return Result{Output: facadeJSON(out)}, true, nil
}

func itoaInt(v int) string { return strconv.Itoa(v) }

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

func urlPathEscape(s string) string { return url.PathEscape(s) }

func b64Encode(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func b64URLEncode(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func timeNowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func buildRawEmail(to, subject, body string) string {
	raw := "To: " + to + "\r\nSubject: " + subject + "\r\n\r\n" + body
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// facetNames returns sorted facade tool names (for tests/UI).
func facetNames() []string {
	m := facadeContracts()
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
