// Package infer implements the multi-provider OpenAI-compatible router:
// local + cloud endpoints, role-based selection, mode policies, pre-token
// fallback, SSE streaming, embeddings, and thermal-aware budget downshifts.
package infer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"cognos/internal/store"
)

// Client is an HTTP client with sane timeouts (no env proxy surprises on loopback).
var httpClient = &http.Client{
	Timeout: 120 * time.Second,
	Transport: &http.Transport{
		Proxy:                 nil, // loopback providers must bypass proxies
		MaxIdleConns:          8,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	},
}

type Role string

const (
	RoleChat          Role = "chat"
	RoleConsolidation Role = "consolidation"
	RoleEmbedding     Role = "embedding"
	RoleHeavy         Role = "heavy"
)

// Router resolves which provider serves a role under the current mode.
type Router struct {
	DB *store.DB
	// ModeOverride wins over settings when non-empty (per-request selector).
	ModeOverride string
	// ThermalMaxC is the filtered max zone temp; set by the device bridge.
	ThermalMaxC float64
	HasThermal  bool
	BatteryPct  int // -1 unknown
	HasBattery  bool

	healthMu sync.Mutex
}

// Mode returns the effective routing mode.
func (r *Router) Mode() string {
	if r.ModeOverride != "" {
		return r.ModeOverride
	}
	if r.DB != nil {
		if v, ok := r.DB.GetSetting("routing_mode"); ok && v != "" {
			return strings.Trim(v, "\" ")
		}
	}
	return "auto_hybrid"
}

// BudgetMultiplier applies thermal/battery downshifts (1.0 = full).
// Returns the multiplier plus human-readable routing notes.
func (r *Router) BudgetMultiplier() (float64, []string) {
	mult := 1.0
	var notes []string
	if r.HasThermal {
		switch {
		case r.ThermalMaxC > 85:
			mult = 0.5
			notes = append(notes, fmt.Sprintf("thermal %.0f°C >85: budget halved, heavy role restricted", r.ThermalMaxC))
		case r.ThermalMaxC > 70:
			mult = 0.5
			notes = append(notes, fmt.Sprintf("thermal %.0f°C >70: budget halved", r.ThermalMaxC))
		case r.ThermalMaxC > 55:
			mult = 0.75
			notes = append(notes, fmt.Sprintf("thermal %.0f°C >55: budget −25%%", r.ThermalMaxC))
		}
	}
	if r.HasBattery && r.BatteryPct >= 0 && r.BatteryPct <= 15 {
		mult *= 0.75
		notes = append(notes, fmt.Sprintf("battery %d%% ≤15: budget −25%%", r.BatteryPct))
	}
	return mult, notes
}

// EffectiveBudget scales a base budget by thermal policy.
// v3.9: capped by the selected chat/heavy provider's ContextTokens when
// known (>0) — smaller local models must not receive an oversized budget.
// Unknown context ⇒ uncapped with an honest routing note.
func (r *Router) EffectiveBudget(base int) (int, []string) {
	mult, notes := r.BudgetMultiplier()
	b := int(float64(base) * mult)
	if b < 512 {
		b = 512
	}
	capTok, capName := r.providerContextCap()
	if capTok > 0 {
		if b > capTok {
			notes = append(notes, fmt.Sprintf("budget capped to %d by provider %s context", capTok, capName))
			b = capTok
		}
	} else {
		notes = append(notes, "provider context unknown: budget uncapped")
	}
	if b < 512 {
		b = 512
	}
	return b, notes
}

// providerContextCap returns the smallest positive ContextTokens among
// enabled chat/heavy providers (0 = none known).
func (r *Router) providerContextCap() (int, string) {
	best, name := 0, ""
	for _, role := range []Role{RoleChat, RoleHeavy} {
		for _, p := range r.ProvidersFor(role) {
			if p.ContextTokens > 0 && (best == 0 || p.ContextTokens < best) {
				best, name = p.ContextTokens, p.Name
			}
		}
	}
	return best, name
}

// HeavyRestricted reports the v3.9 thermal heavy-role restriction (>85 °C).
func (r *Router) HeavyRestricted() bool {
	return r.HasThermal && r.ThermalMaxC > 85
}

// ProvidersFor returns enabled providers for a role in attempt order
// (priority asc), filtered by mode. Cloud/local mixing follows the mode.
// v3.9: the heavy role is thermally restricted above 85 °C (empty list).
func (r *Router) ProvidersFor(role Role) []store.Provider {
	if role == RoleHeavy && r.HeavyRestricted() {
		return nil
	}
	if r.DB == nil {
		return nil
	}
	all, err := r.DB.ListProviders()
	if err != nil {
		return nil
	}
	mode := r.Mode()
	var out []store.Provider
	for _, p := range all {
		if !p.Enabled {
			continue
		}
		if !p.HasRole(string(role)) {
			continue
		}
		switch mode {
		case "local_only":
			if p.Kind != "local" {
				continue
			}
		case "cloud_only":
			if p.Kind != "cloud" {
				continue
			}
		default: // auto_hybrid: cloud first when configured (faster), else local
			_ = mode
		}
		out = append(out, p)
	}
	// Attempt order: priority asc, then cloud before local in auto_hybrid,
	// local before cloud in local_only (already filtered), stable otherwise.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		if mode == "auto_hybrid" {
			return out[i].Kind == "cloud" && out[j].Kind != "cloud"
		}
		return false
	})
	// Health-aware reorder (breaker state, then latency EWMA). Priority
	// groups are preserved only within equal health — a dead provider must
	// never head the queue just because it was configured first.
	return r.orderByHealth(out)
}

// HasAnyProvider reports whether any enabled chat-capable provider exists.
func (r *Router) HasAnyProvider() bool { return len(r.ProvidersFor(RoleChat)) > 0 }

// ---------- chat ----------

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// Parts carries OpenAI multimodal content parts (text/image_url).
	// When non-empty it replaces Content on the wire.
	Parts []map[string]any `json:"-"`
}

// wire renders the message for the API payload: string content normally,
// parts array when multimodal content is present.
func (m Message) wire() map[string]any {
	if len(m.Parts) > 0 {
		return map[string]any{"role": m.Role, "content": m.Parts}
	}
	return map[string]any{"role": m.Role, "content": m.Content}
}

func wireMessages(msgs []Message) []map[string]any {
	out := make([]map[string]any, len(msgs))
	for i, m := range msgs {
		out[i] = m.wire()
	}
	return out
}

// ToolDef is one provider-native function definition (OpenAI-compatible).
// Strict mode is requested when the provider opts in; servers that reject
// strict fall back to best-effort schemas (validation still runs locally).
type ToolDef struct {
	Type     string         `json:"type"` // "function"
	Function ToolFunction   `json:"function"`
}

// ToolFunction is the standard OpenAI-compatible nested function descriptor.
type ToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
	Strict      *bool  `json:"strict,omitempty"`
}

// ToolCall is one parsed native tool invocation.
type ToolCall struct {
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
	// RawArguments is the provider's JSON string fragment, kept for audit.
	RawArguments string `json:"raw_arguments,omitempty"`
}

type ChatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Stream      bool      `json:"stream"`
	Temperature *float64  `json:"temperature,omitempty"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
	// Tools/ToolChoice carry provider-native function calling (Cronos
	// Stage 3). Empty ⇒ plain completion (local JSON fallback path).
	Tools      []ToolDef `json:"tools,omitempty"`
	ToolChoice string    `json:"tool_choice,omitempty"`
}

// MarshalJSON renders Messages via wire() so Parts survive the round trip.
func (c ChatRequest) MarshalJSON() ([]byte, error) {
	type alias struct {
		Model       string           `json:"model"`
		Messages    []map[string]any `json:"messages"`
		Stream      bool             `json:"stream"`
		Temperature *float64         `json:"temperature,omitempty"`
		MaxTokens   int              `json:"max_tokens,omitempty"`
		Tools       []ToolDef        `json:"tools,omitempty"`
		ToolChoice  string           `json:"tool_choice,omitempty"`
	}
	return json.Marshal(alias{
		Model: c.Model, Messages: wireMessages(c.Messages), Stream: c.Stream,
		Temperature: c.Temperature, MaxTokens: c.MaxTokens,
		Tools: c.Tools, ToolChoice: c.ToolChoice,
	})
}

// Usage mirrors OpenAI usage when returned.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// StreamEvent is one decoded SSE chunk (or a terminal error).
type StreamEvent struct {
	Delta string // text delta ("" for non-content chunks)
	Done  bool
	Err   error
	Usage *Usage
	// ToolCalls accumulates native tool-call fragments for this chunk
	// (streaming providers split arguments across deltas; callers that
	// need complete calls should use ChatWithToolsOnce).
	ToolCalls []ToolCall
}

func joinURL(base, path string) string {
	return strings.TrimSuffix(base, "/") + path
}

// doReq issues one provider request. Key selection: when a key pool exists
// for the provider, the next pooled key wins (round-robin); otherwise the
// provider's static key. Pool keys never appear in logs or errors.
func doReq(ctx context.Context, p store.Provider, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, joinURL(p.BaseURL, path), body)
	if err != nil {
		return nil, err
	}
	key := p.APIKey
	if poolKey := nextPoolKey(p); poolKey != "" {
		key = poolKey
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "text/event-stream, application/json")
	return httpClient.Do(req)
}

// ProbeModels asks a provider for /models (used for local-endpoint detection).
func ProbeModels(ctx context.Context, p store.Provider) ([]string, error) {
	ctx2, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	resp, err := doReq(ctx2, p, "GET", "/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("models status %d", resp.StatusCode)
	}
	var v struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, err
	}
	out := make([]string, len(v.Data))
	for i, m := range v.Data {
		out[i] = m.ID
	}
	return out, nil
}

// pickModel chooses the model: preferred if offered, else first listed.
func pickModel(p store.Provider, preferred string, offered []string) string {
	if preferred != "" {
		for _, m := range offered {
			if m == preferred {
				return preferred
			}
		}
		if len(offered) == 0 {
			return preferred
		}
	}
	if len(offered) > 0 {
		return offered[0]
	}
	ms := p.Models
	if len(ms) > 0 {
		return ms[0]
	}
	return preferred
}

type streamToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string           `json:"content"`
			ToolCalls []streamToolCall `json:"tool_calls"`
		} `json:"delta"`
		Text string `json:"text"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

// StreamChat streams a completion from one provider. The returned channel
// yields deltas; a non-nil Err on an event is terminal (mid-stream failure is
// surfaced honestly — callers must not silently restart).
func StreamChat(ctx context.Context, p store.Provider, model string, messages []Message) (<-chan StreamEvent, error) {
	payload, _ := json.Marshal(ChatRequest{Model: model, Messages: messages, Stream: true})
	resp, err := doReq(ctx, p, "POST", "/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("provider %s returned %d: %s", p.Name, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	// Resolve the model server-side when caller passed "".
	if model == "" {
		if offered, err := ProbeModels(ctx, p); err == nil {
			model = pickModel(p, "", offered)
		}
	}
	ch := make(chan StreamEvent, 16)
	go func() {
		defer resp.Body.Close()
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		sentAny := false
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			var c streamChunk
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				continue
			}
			for _, ch2 := range c.Choices {
				txt := ch2.Delta.Content
				if txt == "" {
					txt = ch2.Text
				}
				if txt != "" {
					sentAny = true
					select {
					case ch <- StreamEvent{Delta: txt}:
					case <-ctx.Done():
						return
					}
				}
				if len(ch2.Delta.ToolCalls) > 0 {
					var calls []ToolCall
					for _, tc := range ch2.Delta.ToolCalls {
						calls = append(calls, ToolCall{ID: tc.ID, Name: tc.Function.Name, RawArguments: tc.Function.Arguments})
					}
					select {
					case ch <- StreamEvent{ToolCalls: calls}:
					case <-ctx.Done():
						return
					}
				}
			}
			if c.Usage != nil {
				select {
				case ch <- StreamEvent{Usage: c.Usage}:
				case <-ctx.Done():
					return
				}
			}
		}
		if err := sc.Err(); err != nil {
			select {
			case ch <- StreamEvent{Err: err}:
			default:
			}
			return
		}
		_ = sentAny
		select {
		case ch <- StreamEvent{Done: true}:
		case <-ctx.Done():
		}
	}()
	return ch, nil
}

// ChatOnce runs a non-streaming completion (used by the consolidator/heavy role).
func ChatOnce(ctx context.Context, p store.Provider, model string, messages []Message) (string, *Usage, error) {
	if model == "" {
		if offered, err := ProbeModels(ctx, p); err == nil {
			model = pickModel(p, "", offered)
		}
	}
	payload, _ := json.Marshal(ChatRequest{Model: model, Messages: messages, Stream: false})
	resp, err := doReq(ctx, p, "POST", "/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", nil, fmt.Errorf("provider %s returned %d: %s", p.Name, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var v struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Usage *Usage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", nil, err
	}
	if len(v.Choices) == 0 {
		return "", v.Usage, fmt.Errorf("empty completion")
	}
	txt := v.Choices[0].Message.Content
	if txt == "" {
		txt = v.Choices[0].Text
	}
	return txt, v.Usage, nil
}

// ChatOnceUsage is ChatOnce with an explicit model override support kept
// identical (model=="" ⇒ first offered). v4 invoke_model uses this so
// usage accounting never has to guess. Alias kept separate for clarity.
func ChatOnceUsage(ctx context.Context, p store.Provider, model string, messages []Message) (string, *Usage, error) {
	return ChatOnce(ctx, p, model, messages)
}

// parseToolArguments decodes a provider tool-call arguments string into a
// map. Empty/malformed arguments become an empty map (validation upstream
// will reject missing required fields with a readable error).
func parseToolArguments(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return map[string]any{}
	}
	if m == nil {
		return map[string]any{}
	}
	return m
}

// ChatWithToolsOnce runs a non-streaming completion with provider-native
// tool definitions. It returns the text content plus any complete native
// tool calls. When the provider returns no native calls, callers can
// still parse the legacy {"name":...,"args":...} JSON from the text —
// that fallback is what keeps small local models working (Cronos Stage 3).
func ChatWithToolsOnce(ctx context.Context, p store.Provider, model string, messages []Message, tools []ToolDef) (string, []ToolCall, *Usage, error) {
	if model == "" {
		if offered, err := ProbeModels(ctx, p); err == nil {
			model = pickModel(p, "", offered)
		}
	}
	choice := ""
	if len(tools) > 0 {
		choice = "auto"
	}
	payload, _ := json.Marshal(ChatRequest{Model: model, Messages: messages, Stream: false, Tools: tools, ToolChoice: choice})
	resp, err := doReq(ctx, p, "POST", "/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", nil, nil, fmt.Errorf("provider %s returned %d: %s", p.Name, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var v struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Usage *Usage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", nil, nil, err
	}
	if len(v.Choices) == 0 {
		return "", nil, v.Usage, fmt.Errorf("empty completion")
	}
	txt := v.Choices[0].Message.Content
	if txt == "" {
		txt = v.Choices[0].Text
	}
	var calls []ToolCall
	for _, tc := range v.Choices[0].Message.ToolCalls {
		calls = append(calls, ToolCall{
			ID: tc.ID, Name: tc.Function.Name,
			Arguments: parseToolArguments(tc.Function.Arguments), RawArguments: tc.Function.Arguments,
		})
	}
	return txt, calls, v.Usage, nil
}

// ChatOnce2 is a convenience: non-streaming completion, first offered model.
func ChatOnce2(ctx context.Context, p store.Provider, messages []Message) (string, error) {
	model := ""
	if len(p.Models) > 0 {
		model = p.Models[0]
	}
	s, _, err := ChatOnce(ctx, p, model, messages)
	return s, err
}

// Embed calls /embeddings. Returns nil,nil when unavailable (caller falls back).
func Embed(ctx context.Context, p store.Provider, model string, texts []string) ([]store.Embedding, error) {
	if model == "" {
		if offered, err := ProbeModels(ctx, p); err == nil {
			model = pickModel(p, "", offered)
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"model": model, "input": texts,
	})
	resp, err := doReq(ctx, p, "POST", "/embeddings", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("embed status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var v struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, err
	}
	out := make([]store.Embedding, len(texts))
	for _, d := range v.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	return out, nil
}
