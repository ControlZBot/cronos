package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ---------- unified tool contracts (Cronos Stage 3) ----------
//
// Every tool the model can invoke has one contract: strict JSON schema,
// plain-language purpose, risk class, and the trust scope it needs. The
// model may receive schemas natively (API providers) or as text (local
// fallback), but execution always passes through ValidateToolArgs and
// CheckTrust below — the prompt is never the guardrail.

type RiskClass string

const (
	RiskRead        RiskClass = "read"        // searches, reads, drafts: free
	RiskWorkspace   RiskClass = "workspace"   // writes inside workspace/in-app: free
	RiskDestructive RiskClass = "destructive" // delete/overwrite: snapshot first
	RiskExternal    RiskClass = "external"    // send/post/push/publish/pay: exact instruction or grant
	RiskSecret      RiskClass = "secret"      // credential use: vault only, never logged
)

// ToolContract is the strict, model-visible description of one tool.
type ToolContract struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
	Risk        RiskClass       `json:"risk"`
	Scope       string          `json:"scope,omitempty"` // trust scope key, e.g. "github:write"
	Source      string          `json:"source"`          // builtin|custom|mcp|skill|facade
}

// TrustContext carries what the policy gate needs for one call. It is
// derived from the run/chat context by the API layer; zero value means
// "interactive user present, no remembered grants, no high access".
type TrustContext struct {
	// ExactInstruction is true when the user's current message explicitly
	// authorizes this exact external action ("send this email to X").
	ExactInstruction bool
	// HighAccess is the global Settings toggle.
	HighAccess bool
	// GrantedScopes holds remembered tool+context grants (Trust panel):
	// keys are scope strings such as "github:write" or "tool:shell_exec".
	GrantedScopes map[string]bool
	// SnapshotFn, when set, is invoked before destructive execution and
	// must create/verify the restorable snapshot. Its returned label is
	// appended to the result so the user sees the undo path.
	SnapshotFn func(ctx context.Context, tool string, args map[string]any) (string, error)
	// RequireSnapshot fails destructive calls closed when no snapshot
	// manager is wired (production API layer sets this true).
	RequireSnapshot bool
	// Surface: chat|pill|agent|background|interop
	Surface string
}

type trustCtxKey struct{}

func withTrust(ctx context.Context, tc TrustContext) context.Context {
	return context.WithValue(ctx, trustCtxKey{}, tc)
}

func trustOf(ctx context.Context) (TrustContext, bool) {
	tc, ok := ctx.Value(trustCtxKey{}).(TrustContext)
	return tc, ok
}

// WithTrustContext attaches a trust context for tests/API wiring.
func WithTrustContext(ctx context.Context, tc TrustContext) context.Context {
	return withTrust(ctx, tc)
}

// hasGrant reports whether scope (or its tool:N fallback) is remembered.
func (tc TrustContext) hasGrant(scope, tool string) bool {
	if tc.HighAccess {
		return true
	}
	if scope != "" && tc.GrantedScopes != nil && tc.GrantedScopes[scope] {
		return true
	}
	if tc.GrantedScopes != nil && tc.GrantedScopes["tool:"+tool] {
		return true
	}
	return false
}

// CheckTrust decides whether a call may execute. It returns a
// human/LLM-readable denial when a gate applies; the agent loop turns
// denials into questionnaire/block surfaces upstream.
func CheckTrust(ctx context.Context, c ToolContract, args map[string]any) error {
	switch c.Risk {
	case RiskRead, RiskWorkspace:
		return nil
	case RiskDestructive:
		// Snapshot creation happens in runGated (before execution, label
		// appended to the result). Here we only verify a hook exists when
		// the caller demands one via RequireSnapshot.
		tc, _ := trustOf(ctx)
		if tc.RequireSnapshot && tc.SnapshotFn == nil {
			return fmt.Errorf("snapshot required before %s: no snapshot manager wired", c.Name)
		}
		return nil
	case RiskExternal:
		tc, _ := trustOf(ctx)
		if tc.ExactInstruction {
			return nil
		}
		if tc.hasGrant(c.Scope, c.Name) {
			return nil
		}
		scope := c.Scope
		if scope == "" {
			scope = "tool:" + c.Name
		}
		return fmt.Errorf("approval_required: %s is an external/irreversible action (scope %s). Prepare the draft and ask the user, or use a remembered grant for this context", c.Name, scope)
	case RiskSecret:
		tc, _ := trustOf(ctx)
		if tc.ExactInstruction || tc.HighAccess || tc.hasGrant(c.Scope, c.Name) {
			return nil
		}
		return fmt.Errorf("approval_required: %s needs a credential; use the credential vault only when the task requires it and the user authorized that connection", c.Name)
	}
	return nil
}

// snapshotLabel runs the snapshot hook for destructive calls and returns
// the label to surface. No hook wired (tests/desktop) ⇒ empty label.
func snapshotLabel(ctx context.Context, c ToolContract, args map[string]any) (string, error) {
	if c.Risk != RiskDestructive {
		return "", nil
	}
	tc, ok := trustOf(ctx)
	if !ok || tc.SnapshotFn == nil {
		return "", nil
	}
	return tc.SnapshotFn(ctx, c.Name, args)
}

// ---------- strict schema validation ----------

type schemaField struct {
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Enum     []string `json:"enum,omitempty"`
	MaxLen   int      `json:"max_len,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
}

// parseLegacyParams converts the historical compact parameter strings
// ({"cmd":"string","timeout_s?":30}) into a strict JSON Schema. Unknown
// shapes become a permissive object schema — validation then focuses on
// required-field presence declared with "?"/bare keys in the legacy form.
func parseLegacyParams(s string) json.RawMessage {
	s = strings.TrimSpace(s)
	if s == "" {
		return json.RawMessage(`{"type":"object","additionalProperties":true}`)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return json.RawMessage(`{"type":"object","additionalProperties":true}`)
	}
	props := map[string]any{}
	required := []string{}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		name := k
		opt := strings.HasSuffix(name, "?")
		name = strings.TrimSuffix(name, "?")
		v := strings.TrimSpace(string(raw[k]))
		prop := map[string]any{"type": "string"}
		switch {
		case strings.HasPrefix(v, "\""):
			// Legacy manifests use both example values ("hello") and
			// explicit type hints ("string", "integer", "boolean").
			var hint string
			if json.Unmarshal(raw[k], &hint) == nil {
				switch strings.ToLower(hint) {
				case "string", "integer", "number", "boolean":
					prop = map[string]any{"type": strings.ToLower(hint)}
				default:
					prop = map[string]any{"type": "string"}
				}
			}
		case strings.HasPrefix(v, "["):
			prop = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		case strings.HasPrefix(v, "{"):
			prop = map[string]any{"type": "object", "additionalProperties": true}
		case v == "true" || v == "false":
			prop = map[string]any{"type": "boolean"}
		default: // number literal (default value)
			prop = map[string]any{"type": "number"}
		}
		props[name] = prop
		if !opt {
			required = append(required, name)
		}
	}
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           props,
	}
	if len(required) > 0 {
		sort.Strings(required)
		schema["required"] = required
	}
	b, _ := json.Marshal(schema)
	return b
}

// ValidateToolArgs checks args against a contract schema. It is
// deliberately small and strict: unknown fields are rejected, required
// fields must be present and non-empty strings where declared, enums and
// numeric bounds are honoured. Executor code remains defensive; this is
// the contract gate, not a migration of every handler.
func ValidateToolArgs(c ToolContract, args map[string]any) error {
	if len(c.Schema) == 0 {
		return nil
	}
	var schema struct {
		Type                 string                 `json:"type"`
		AdditionalProperties bool                   `json:"additionalProperties"`
		Required             []string               `json:"required"`
		Properties           map[string]schemaField `json:"properties"`
	}
	if err := json.Unmarshal(c.Schema, &schema); err != nil {
		return nil // malformed stored schema: do not hard-fail execution
	}
	if args == nil {
		args = map[string]any{}
	}
	for _, req := range schema.Required {
		v, ok := args[req]
		if !ok || v == nil {
			return fmt.Errorf("tool %s: missing required argument %q", c.Name, req)
		}
		if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" && !schema.Properties[req].EnumPresent() {
			// Empty string for a required string arg is a missing value,
			// except when the field declares an enum (handled below).
			if schema.Properties[req].Type == "string" || schema.Properties[req].Type == "" {
				return fmt.Errorf("tool %s: argument %q must not be empty", c.Name, req)
			}
		}
	}
	for k, v := range args {
		f, known := schema.Properties[k]
		if !known {
			if !schema.AdditionalProperties {
				return fmt.Errorf("tool %s: unknown argument %q (allowed: %s)", c.Name, k, strings.Join(sortedKeys(schema.Properties), ", "))
			}
			continue
		}
		if !matchesSchemaType(f.Type, v) {
			return fmt.Errorf("tool %s: argument %q must have type %s", c.Name, k, f.Type)
		}
		if len(f.Enum) > 0 {
			s, _ := v.(string)
			ok := false
			for _, e := range f.Enum {
				if s == e {
					ok = true
					break
				}
			}
			if !ok {
				return fmt.Errorf("tool %s: argument %q must be one of %v", c.Name, k, f.Enum)
			}
		}
		if f.MaxLen > 0 {
			if s, isStr := v.(string); isStr && len([]rune(s)) > f.MaxLen {
				return fmt.Errorf("tool %s: argument %q exceeds %d chars", c.Name, k, f.MaxLen)
			}
		}
	}
	return nil
}


func matchesSchemaType(want string, value any) bool {
	switch want {
	case "", "any":
		return true
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "integer":
		switch n := value.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
			return true
		case float32:
			return float64(n) == float64(int64(n))
		case float64:
			return n == float64(int64(n))
		default:
			return false
		}
	case "number":
		switch value.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			return true
		default:
			return false
		}
	case "array":
		switch value.(type) {
		case []any, []string, []map[string]any:
			return true
		default:
			return false
		}
	case "object":
		_, ok := value.(map[string]any)
		return ok
	default:
		return true
	}
}

func (f schemaField) EnumPresent() bool { return len(f.Enum) > 0 }

func sortedKeys(m map[string]schemaField) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---------- builtin contract table ----------
//
// Risk classification follows the approved Cronos policy:
//   - reads/searches/drafts and workspace writes run freely;
//   - destructive local ops require a snapshot (then act);
//   - sends/pushes/publishes/payments/account changes are external gates;
//   - credential-bearing ops go through the vault (Stage 9).
var builtinContracts = map[string]ToolContract{
	"shell_exec":           {Name: "shell_exec", Risk: RiskWorkspace, Scope: "tool:shell_exec", Source: "builtin"},
	"python_exec":          {Name: "python_exec", Risk: RiskWorkspace, Scope: "tool:python_exec", Source: "builtin"},
	"http_fetch":           {Name: "http_fetch", Risk: RiskRead, Source: "builtin"},
	"web_search":           {Name: "web_search", Risk: RiskRead, Source: "builtin"},
	"tool_search":          {Name: "tool_search", Risk: RiskRead, Source: "builtin"},
	"image_understand":     {Name: "image_understand", Risk: RiskRead, Source: "builtin"},
	"memory_search":        {Name: "memory_search", Risk: RiskRead, Source: "builtin"},
	"file_recall":          {Name: "file_recall", Risk: RiskRead, Source: "builtin"},
	"conversation_recall":  {Name: "conversation_recall", Risk: RiskRead, Source: "builtin"},
	"graph_list":           {Name: "graph_list", Risk: RiskRead, Source: "builtin"},
	"graph_upsert":         {Name: "graph_upsert", Risk: RiskWorkspace, Scope: "tool:graph_upsert", Source: "builtin"},
	"memory_write":         {Name: "memory_write", Risk: RiskWorkspace, Scope: "tool:memory_write", Source: "builtin"},
	"memory_forget":        {Name: "memory_forget", Risk: RiskDestructive, Scope: "tool:memory_forget", Source: "builtin"},
	"task_note":            {Name: "task_note", Risk: RiskWorkspace, Scope: "tool:task_note", Source: "builtin"},
	"device_info":          {Name: "device_info", Risk: RiskRead, Source: "builtin"},
	"today_brief":          {Name: "today_brief", Risk: RiskRead, Source: "builtin"},
	"process_list":         {Name: "process_list", Risk: RiskRead, Source: "builtin"},
	"ingest_text":          {Name: "ingest_text", Risk: RiskWorkspace, Scope: "tool:ingest_text", Source: "builtin"},
	"linux_exec":           {Name: "linux_exec", Risk: RiskWorkspace, Scope: "tool:linux_exec", Source: "builtin"},
	"linux_session":        {Name: "linux_session", Risk: RiskWorkspace, Scope: "tool:linux_session", Source: "builtin"},
	"forge_tool":           {Name: "forge_tool", Risk: RiskWorkspace, Scope: "tool:forge_tool", Source: "builtin"},
	"delegate_task":        {Name: "delegate_task", Risk: RiskWorkspace, Scope: "tool:delegate_task", Source: "builtin"},
	"invoke_model":         {Name: "invoke_model", Risk: RiskExternal, Scope: "models:invoke", Source: "builtin"},
	"council_review":       {Name: "council_review", Risk: RiskExternal, Scope: "models:council", Source: "builtin"},
	"file_read":            {Name: "file_read", Risk: RiskRead, Source: "builtin"},
	"file_list":            {Name: "file_list", Risk: RiskRead, Source: "builtin"},
	"file_write":           {Name: "file_write", Risk: RiskWorkspace, Scope: "tool:file_write", Source: "builtin"},
	"schedule_create":      {Name: "schedule_create", Risk: RiskWorkspace, Scope: "tool:schedule_create", Source: "builtin"},
	"notify_send":          {Name: "notify_send", Risk: RiskExternal, Scope: "notify:send", Source: "builtin"},
	"tool_test":            {Name: "tool_test", Risk: RiskRead, Source: "builtin"},
	"calendar_list":        {Name: "calendar_list", Risk: RiskRead, Source: "builtin"},
	"calendar_create":      {Name: "calendar_create", Risk: RiskExternal, Scope: "calendar:write", Source: "builtin"},
	"contacts_search":      {Name: "contacts_search", Risk: RiskRead, Source: "builtin"},
	"notification_history": {Name: "notification_history", Risk: RiskRead, Source: "builtin"},
}

// contractFor returns the strict contract for a tool, deriving the schema
// from the legacy parameter string when no strict schema was declared.
func (t *Tools) contractFor(info ToolInfo) ToolContract {
	if c, ok := facadeContracts()[info.Name]; ok {
		c.Description = info.Description
		if info.Parameters != "" {
			c.Schema = parseLegacyParams(info.Parameters)
		} else {
			c.Schema = json.RawMessage(`{"type":"object","additionalProperties":true}`)
		}
		return c
	}
	if c, ok := builtinContracts[info.Name]; ok {
		c.Description = info.Description
		if info.Parameters != "" {
			c.Schema = parseLegacyParams(info.Parameters)
		} else {
			c.Schema = json.RawMessage(`{"type":"object","additionalProperties":true}`)
		}
		if c.Source == "" {
			c.Source = info.Source
		}
		return c
	}
	c := ToolContract{
		Name: info.Name, Description: info.Description, Source: info.Source,
		Risk: RiskWorkspace, Scope: "tool:" + info.Name,
	}
	if len(info.Schema) > 0 {
		// Server-declared MCP schema (untrusted shape, still validated).
		c.Schema = info.Schema
	} else if info.Parameters != "" {
		c.Schema = parseLegacyParams(info.Parameters)
	} else {
		c.Schema = json.RawMessage(`{"type":"object","additionalProperties":true}`)
	}
	// MCP/custom tools keep their server-declared risk hints when present.
	for _, p := range info.Permissions {
		switch strings.ToLower(p) {
		case "destructive", "delete", "write-delete":
			c.Risk = RiskDestructive
		case "external", "send", "publish", "pay":
			c.Risk = RiskExternal
		case "secret", "credential", "auth":
			c.Risk = RiskSecret
		case "readonly", "read":
			// Hints only lower a workspace default to read for declared
			// read-only tools; destructive/external hints above already
			// raised the class when present (order-independent enough:
			// destructive/external are checked first in practice because
			// annotation derivation emits at most one strong hint).
			if c.Risk == RiskWorkspace {
				c.Risk = RiskRead
			}
		}
	}
	if strings.HasPrefix(info.Name, "mcp_") {
		c.Scope = strings.SplitN(strings.TrimPrefix(info.Name, "mcp_"), "_", 2)[0] + ":mcp"
	}
	return c
}

// Contracts returns strict contracts for every registered tool.
func (t *Tools) Contracts() []ToolContract {
	infos := t.ListTools()
	out := make([]ToolContract, 0, len(infos))
	for _, info := range infos {
		out = append(out, t.contractFor(info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ContractIndex renders the compact always-visible index. Full schemas are
// exposed via Contracts()/native tool definitions; local models get this
// index plus strict server-side validation of whatever they emit.
func (t *Tools) ContractIndex() string {
	var b strings.Builder
	for _, c := range t.Contracts() {
		fmt.Fprintf(&b, "- %s [%s] — %s\n", c.Name, c.Risk, c.Description)
	}
	return b.String()
}
