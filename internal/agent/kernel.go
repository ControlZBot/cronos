package agent

// v4 agent kernel: subagent delegation (delegate_task), cross-model
// invocation (invoke_model), council-on-demand (council_review), role
// presets, and jailed file tools. Design rules (researched): children are
// context-isolated, flat by default, never address the user, return a
// structured contract; councils only when signal justifies spend and
// dissent is shown, never faked.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cognos/internal/store"
)

// --- v4.1 council auto-trigger --------------------------------------------
//
// Dissent markers: small, documented, deterministic. A verifier child's
// summary (or a failed verify step's output) containing any marker counts
// as disagreement. No LLM call is spent deciding whether to spend.
var dissentMarkers = []string{
	"disagree", "contradict", "does not hold", "doesn't hold", "low confidence",
	"not supported", "refuted", "fails verification", "verification failed",
	"majority disagree", "evidence conflicts",
}

// HasDissent reports whether text contains a dissent marker.
func HasDissent(text string) bool {
	lower := strings.ToLower(text)
	for _, m := range dissentMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// DissentMarker returns the first matched marker ("" if none).
func DissentMarker(text string) string {
	lower := strings.ToLower(text)
	for _, m := range dissentMarkers {
		if strings.Contains(lower, m) {
			return m
		}
	}
	return ""
}

// ProviderFamilyKey groups providers by upstream identity: same base URL
// (or same kind+name when URL empty) = same family. Two keys at one
// endpoint (e.g. Ollama + a second local preset) are ONE family — asking
// both is not diversity.
func ProviderFamilyKey(p store.Provider) string {
	if u := strings.TrimSpace(p.BaseURL); u != "" {
		return "url:" + strings.TrimRight(strings.ToLower(u), "/")
	}
	return strings.ToLower(strings.TrimSpace(p.Kind)) + ":" + strings.ToLower(strings.TrimSpace(p.Name))
}

// SelectCouncilMembers picks at most 3 members, one per distinct family,
// in provider priority order. Each member is "provider:model" with the
// provider's first listed model. Returns (members, families) — families
// <2 means auto-council must skip honestly.
func SelectCouncilMembers(providers []store.Provider) (members []string, families int) {
	seen := map[string]bool{}
	for _, p := range providers {
		if !p.Enabled || len(p.Models) == 0 {
			continue
		}
		fam := ProviderFamilyKey(p)
		if seen[fam] {
			continue
		}
		seen[fam] = true
		members = append(members, p.Name+":"+p.Models[0])
		if len(members) >= 3 {
			break
		}
	}
	families = len(seen)
	if len(members) < families {
		families = len(members)
	}
	return members, families
}

// RolePreset scopes a subagent: allowed tools + guidance + default budget.
type RolePreset struct {
	Tools    []string
	Guidance string
	Budget   int // est. tokens; 0 = engine inheritance
}

var rolePresets = map[string]RolePreset{
	"researcher": {
		Tools:    []string{"memory_search", "graph_list", "web_search", "http_fetch", "file_read", "file_list", "today_brief", "device_info", "notification_history", "invoke_model"},
		Guidance: "Gather evidence. Prefer primary sources and memory. Cite what you found; mark uncertainty explicitly.",
		Budget:   0,
	},
	"coder": {
		Tools:    []string{"file_read", "file_list", "file_write", "shell_exec", "python_exec", "linux_exec", "memory_search", "graph_list", "forge_tool", "tool_test", "invoke_model"},
		Guidance: "Implement carefully. Read before writing. Verify by running code/tests. Report files touched.",
		Budget:   0,
	},
	"verifier": {
		Tools:    []string{"memory_search", "graph_list", "file_read", "file_list", "shell_exec", "invoke_model", "today_brief"},
		Guidance: "Try to falsify the claim/answer. Independent checks only; report disagreements verbatim.",
		Budget:   0,
	},
	"scribe": {
		Tools:    []string{"memory_write", "graph_upsert", "file_write", "file_read", "task_note", "ingest_text", "memory_search", "graph_list"},
		Guidance: "Record facts precisely with provenance. Prefer memory_write; never invent details.",
		Budget:   0,
	},
}

// RoleNames returns preset names (sorted, for UI/docs).
func RoleNames() []string {
	out := make([]string, 0, len(rolePresets))
	for k := range rolePresets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func strArg(args map[string]any, k string) string {
	if v, ok := args[k].(string); ok {
		return v
	}
	return ""
}

func numArg(args map[string]any, k string, def float64) float64 {
	switch v := args[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	}
	return def
}

func boolArg(args map[string]any, k string, def bool) bool {
	if v, ok := args[k].(bool); ok {
		return v
	}
	return def
}

func stringListArg(args map[string]any, k string) []string {
	raw, _ := args[k].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// delegateTask implements delegate_task. The actual child run is spawned by
// Tools.DelegateFn (wired by the API layer to Engine.StartOpts so depth/caps
// live in one place); this method validates args, enforces depth policy,
// applies role scoping, and shapes the result contract.
func (t *Tools) delegateTask(ctx context.Context, args map[string]any) (Result, error) {
	goal := strings.TrimSpace(strArg(args, "goal"))
	if goal == "" {
		return Result{}, fmt.Errorf("delegate_task requires goal")
	}
	if t.DelegateFn == nil {
		return Result{}, fmt.Errorf("delegate_task unavailable: subagent kernel not wired on this build")
	}
	sc, _ := scopeOf(ctx)
	allowNested := boolArg(args, "allow_nested", false)
	if sc.depth >= 1 && !allowNested {
		return Result{}, fmt.Errorf("delegate_task refused: subagents are flat by default (depth 1); pass allow_nested=true at depth 0 to permit one nesting level")
	}
	if sc.depth >= 2 {
		return Result{}, fmt.Errorf("delegate_task refused: max depth 2 reached")
	}
	role := strArg(args, "role")
	if role == "" {
		role = "researcher"
	}
	preset, known := rolePresets[role]
	var allowTools []string
	if known {
		allowTools = append(allowTools, preset.Tools...)
	} else {
		// Unknown role: fall back to the caller's allow_tools (validated below)
		// or a minimal read-only set. Never silently grant everything.
		allowTools = []string{"memory_search", "graph_list", "file_read", "file_list"}
	}
	if extra := stringListArg(args, "allow_tools"); len(extra) > 0 {
		// Intersect with the preset (a child can only narrow, never widen,
		// unless the caller explicitly listed tools without a known role).
		if known {
			set := map[string]bool{}
			for _, x := range allowTools {
				set[x] = true
			}
			var narrowed []string
			for _, x := range extra {
				if set[x] {
					narrowed = append(narrowed, x)
				}
			}
			if len(narrowed) > 0 {
				allowTools = narrowed
			}
		} else {
			allowTools = extra
		}
	}
	// A child never gets delegate_task unless nesting was granted.
	if sc.depth+1 >= 2 || !allowNested {
		allowTools = removeTool(allowTools, "delegate_task")
	} else {
		allowTools = appendUnique(allowTools, "delegate_task")
	}
	timeoutS := int(numArg(args, "timeout_s", 180))
	if timeoutS < 10 {
		timeoutS = 10
	}
	if timeoutS > 600 {
		timeoutS = 600
	}
	budget := int(numArg(args, "budget_tokens", 0))
	if budget == 0 && known {
		budget = preset.Budget
	}
	ctxText := strArg(args, "context")
	out, err := t.DelegateFn(ctx, goal, ctxText, role, strArg(args, "model"), timeoutS, allowNested, budget, allowTools)
	if err != nil {
		return Result{}, err
	}
	return Result{Output: out}, nil
}

func removeTool(list []string, name string) []string {
	out := list[:0]
	for _, s := range list {
		if s != name {
			out = append(out, s)
		}
	}
	return out
}

func appendUnique(list []string, v string) []string {
	for _, s := range list {
		if s == v {
			return list
		}
	}
	return append(list, v)
}

// invokeModel implements invoke_model via the API-wired InvokeFn.
func (t *Tools) invokeModel(ctx context.Context, args map[string]any) (Result, error) {
	prompt := strings.TrimSpace(strArg(args, "prompt"))
	if prompt == "" {
		return Result{}, fmt.Errorf("invoke_model requires prompt")
	}
	if t.InvokeFn == nil {
		return Result{}, fmt.Errorf("invoke_model unavailable: model router not wired on this build")
	}
	role := strArg(args, "role")
	if role == "" {
		role = "chat"
	}
	reply, tokens, err := t.InvokeFn(ctx, role, strArg(args, "provider"), strArg(args, "model"), prompt, strArg(args, "system"))
	if err != nil {
		return Result{}, err
	}
	out := map[string]any{"reply": reply, "usage_tokens_est": tokens, "role": role}
	b, _ := json.Marshal(out)
	return Result{Output: cappedOutput(b)}, nil
}

// councilReview implements council-on-demand: independent answers from
// distinct provider:model members, then a verifier synthesis that must
// cite disagreement. Gated by caps; dissent is always shown.
func (t *Tools) councilReview(ctx context.Context, args map[string]any) (Result, error) {
	q := strings.TrimSpace(strArg(args, "question"))
	if q == "" {
		return Result{}, fmt.Errorf("council_review requires question")
	}
	if t.InvokeFn == nil {
		return Result{}, fmt.Errorf("council_review unavailable: model router not wired on this build")
	}
	members := stringListArg(args, "models")
	if len(members) == 0 {
		return Result{}, fmt.Errorf("council_review needs explicit models (e.g. [\"openai:gpt-4o-mini\",\"ollama:llama3.1\"]); no silent fan-out to every configured provider")
	}
	if len(members) > 3 {
		members = members[:3]
	}
	type answer struct {
		Member string `json:"member"`
		Answer string `json:"answer"`
		Err    string `json:"err,omitempty"`
	}
	answers := make([]answer, len(members))
	// Independent first opinions — parallel, no shared context.
	done := make(chan int, len(members))
	for i, m := range members {
		go func(idx int, member string) {
			prov, model := splitMember(member)
			reply, _, err := t.InvokeFn(ctx, "chat", prov, model, q, "Answer concisely and note uncertainty.")
			a := answer{Member: member}
			if err != nil {
				a.Err = err.Error()
			} else {
				a.Answer = reply
			}
			answers[idx] = a
			done <- idx
		}(i, m)
	}
	for range members {
		<-done
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Council on: %s\n\n", q)
	for _, a := range answers {
		if a.Err != "" {
			fmt.Fprintf(&sb, "- [%s] ERROR: %s\n", a.Member, a.Err)
		} else {
			fmt.Fprintf(&sb, "- [%s] %s\n", a.Member, truncate(a.Answer, 1500))
		}
	}
	// Verifier synthesis (first healthy member's router path via role chat).
	verifierPrompt := "You are the council verifier. Given the question and member answers below, produce: (1) consensus if any, (2) disagreements verbatim, (3) your best-supported conclusion with confidence. Never invent agreement.\n\n" + sb.String()
	synth, _, err := t.InvokeFn(ctx, "chat", "", "", verifierPrompt, "Verifier. Be precise about dissent.")
	if err != nil {
		sb.WriteString("\nVerifier synthesis unavailable: " + err.Error() + "\n")
	} else {
		sb.WriteString("\nVerifier synthesis:\n" + truncate(synth, 2500) + "\n")
	}
	sb.WriteString("\nNote: council diversity helps only across model families; treat consensus from near-identical models as weak evidence.\n")
	return Result{Output: cappedOutput([]byte(sb.String()))}, nil
}

func splitMember(m string) (provider, model string) {
	if i := strings.Index(m, ":"); i > 0 {
		return m[:i], m[i+1:]
	}
	return "", m
}

// --- jailed file tools -----------------------------------------------------

func (t *Tools) jailPath(p string) (string, error) {
	if p == "" {
		return t.DataDir, nil
	}
	if filepath.IsAbs(p) {
		return "", fmt.Errorf("path must be relative to the cognos data dir")
	}
	clean := filepath.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes the cognos data dir")
	}
	base, err := filepath.Abs(t.DataDir)
	if err != nil {
		return "", err
	}
	full := filepath.Join(base, clean)
	rel, err := filepath.Rel(base, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("path escapes the cognos data dir")
	}
	return full, nil
}

func (t *Tools) fileRead(p string) (Result, error) {
	full, err := t.jailPath(p)
	if err != nil {
		return Result{}, err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return Result{}, err
	}
	if len(b) > 64*1024 {
		return Result{}, fmt.Errorf("file too large (%d bytes; cap 64KB for file_read)", len(b))
	}
	return Result{Output: string(b)}, nil
}

func (t *Tools) fileList(p string) (Result, error) {
	full, err := t.jailPath(p)
	if err != nil {
		return Result{}, err
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return Result{}, err
	}
	var sb strings.Builder
	for _, e := range entries {
		kind := "file"
		var size int64
		if e.IsDir() {
			kind = "dir"
		} else if fi, err := e.Info(); err == nil {
			size = fi.Size()
		}
		fmt.Fprintf(&sb, "- %s (%s, %d bytes)\n", e.Name(), kind, size)
	}
	if sb.Len() == 0 {
		sb.WriteString("(empty)\n")
	}
	return Result{Output: sb.String()}, nil
}

func (t *Tools) fileWrite(p, content string) (Result, error) {
	if p == "" {
		return Result{}, fmt.Errorf("path required")
	}
	if len(content) > 256*1024 {
		return Result{}, fmt.Errorf("content too large (cap 256KB)")
	}
	full, err := t.jailPath(p)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		return Result{}, err
	}
	return Result{Output: fmt.Sprintf("wrote %s (%d bytes)", p, len(content))}, nil
}

// toolTest re-runs a forged tool's declared self-tests (Stage B surface;
// implementation lives with the forge hardening in custom.go).
func (t *Tools) toolTest(name string) (Result, error) {
	if name == "" {
		return Result{}, fmt.Errorf("name required")
	}
	t.mu.RLock()
	ct, ok := t.custom[name]
	t.mu.RUnlock()
	if !ok {
		return Result{}, fmt.Errorf("unknown custom tool %q", name)
	}
	tests := ct.Manifest.Tests
	if len(tests) == 0 {
		tests = []TestCase{{Args: map[string]any{}, Success: true}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for i, tc := range tests {
		res, err := t.runCustom(ctx, ct, tc.Args)
		expectFail := tc.ExpectFail
		if err != nil && !expectFail {
			return Result{}, fmt.Errorf("test %d FAILED (unexpected error): %v\noutput: %s", i, err, truncate(res.Output, 1500))
		}
		if err == nil && expectFail {
			return Result{}, fmt.Errorf("test %d FAILED (expected failure): %s", i, truncate(res.Output, 1500))
		}
		if tc.Expect != "" && !strings.Contains(res.Output, tc.Expect) {
			return Result{}, fmt.Errorf("test %d FAILED (expected %q): %s", i, tc.Expect, truncate(res.Output, 1500))
		}
	}
	return Result{Output: fmt.Sprintf("tool %q: %d self-tests passed", name, len(tests))}, nil
}
