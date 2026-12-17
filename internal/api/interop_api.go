// v3.1 interop: OpenAI-compatible surface (/v1/*) + A2A-lite, so external
// agents (Cursor, Continue, other Cronos instances, scripts) can use Cronos
// as a memory-aware provider. Auth reuses withAuth (bearer / device token).
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cognos/internal/agent"
	"cognos/internal/infer"
	"cognos/internal/instruction"
	"cognos/internal/memory"
	"cognos/internal/store"
)

// ---------- /v1/models ----------

func (s *Server) openAIModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	var data []map[string]any
	providersList, _ := s.DB.ListProviders()
	for _, p := range providersList {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			data = append(data, map[string]any{
				"id": m, "object": "model", "owned_by": p.Name,
				"created": 1700000000,
			})
		}
	}
	// Always advertise the memory-packed pseudo-model.
	data = append(data, map[string]any{
		"id": "cognos-memory", "object": "model", "owned_by": "cognos",
		"created": 1700000000,
	})
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}

// ---------- /v1/chat/completions ----------

type oaMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // string | parts array
}

type oaChatReq struct {
	Model    string      `json:"model"`
	Messages []oaMessage `json:"messages"`
	Stream   bool        `json:"stream"`
}

func oaTextContent(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, part := range v {
			if m, ok := part.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					b.WriteString(t)
					b.WriteString("\n")
				}
			}
		}
		return strings.TrimSpace(b.String())
	}
	return ""
}

// openAIChat implements POST /v1/chat/completions. The last user message
// becomes the Pack query (sessionless ephemeral memory: graph + RAG +
// cross-chat recall, no episode persistence), so external agents get
// cognos's memory instead of a bare completion.
func (s *Server) openAIChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var req oaChatReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	var lastUser, system string
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			lastUser = oaTextContent(m.Content)
		case "system":
			system = oaTextContent(m.Content)
		}
	}
	if lastUser == "" {
		writeErr(w, 400, "invalid_request_error", "no user message")
		return
	}
	providers := s.Router.ProvidersFor(infer.RoleChat)
	sysText, userText, _, _ := memory.Pack(s.DB, memory.PackInput{
		BudgetTokens: 4096, System: system, Query: lastUser, Now: time.Now(),
		Embedder: s.embedder(), ActiveTag: s.activeEmbeddingTag(),
		Surface: string(instruction.SurfaceInterop), Mode: s.Router.Mode(),
	})
	msgs := []infer.Message{{Role: "system", Content: sysText}}
	// Include earlier messages verbatim (external agent owns its history).
	for _, m := range req.Messages {
		if m.Role == "system" {
			continue
		}
		msgs = append(msgs, infer.Message{Role: m.Role, Content: oaTextContent(m.Content)})
	}
	if len(providers) == 0 {
		// Honest heuristic fallback (memory-packed answer).
		writeJSON(w, 200, oaChoice(req.Model, "(no provider configured — heuristic mode)\n\n"+userText, "stop", nil))
		return
	}
	p := providers[0]
	model := s.pickChatModel(p, req.Model)
	if req.Stream {
		s.openAIStream(w, r, p, model, msgs, req.Model)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	respText, usage, err := infer.ChatOnce(ctx, p, model, msgs)
	if err != nil {
		writeErr(w, 502, "upstream_error", err.Error())
		return
	}
	writeJSON(w, 200, oaChoice(model, respText, "stop", usage))
}

func oaChoice(model, text, finish string, usage *infer.Usage) map[string]any {
	now := time.Now().Unix()
	out := map[string]any{
		"id": fmt.Sprintf("chatcmpl-%d", now), "object": "chat.completion",
		"created": now, "model": model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text},
			"finish_reason": finish,
		}},
	}
	if usage != nil {
		out["usage"] = map[string]any{
			"prompt_tokens": usage.PromptTokens, "completion_tokens": usage.CompletionTokens,
			"total_tokens": usage.PromptTokens + usage.CompletionTokens,
		}
	}
	return out
}

func (s *Server) openAIStream(w http.ResponseWriter, r *http.Request, p store.Provider, model string, msgs []infer.Message, reqModel string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "no_stream", "server cannot stream")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch, err := infer.StreamChat(r.Context(), p, model, msgs)
	if err != nil {
		writeErr(w, 502, "upstream_error", err.Error())
		return
	}
	now := time.Now().Unix()
	id := fmt.Sprintf("chatcmpl-%d", now)
	send := func(delta map[string]any, finish any) {
		chunk := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": now, "model": model,
			"choices": []map[string]any{{
				"index": 0, "delta": delta, "finish_reason": finish,
			}},
		}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", string(b))
		flusher.Flush()
	}
	send(map[string]any{"role": "assistant", "content": ""}, nil)
	for d := range ch {
		if d.Delta != "" {
			send(map[string]any{"content": d.Delta}, nil)
		}
		if d.Err != nil {
			break
		}
	}
	send(map[string]any{}, "stop")
	fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}

// ---------- /v1/embeddings ----------

func (s *Server) openAIEmbeddings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var req struct {
		Model string `json:"model"`
		Input any    `json:"input"` // string | []string
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	var texts []string
	switch v := req.Input.(type) {
	case string:
		texts = []string{v}
	case []any:
		for _, t := range v {
			if str, ok := t.(string); ok {
				texts = append(texts, str)
			}
		}
	}
	if len(texts) == 0 {
		writeErr(w, 400, "invalid_request_error", "input required")
		return
	}
	providers := s.Router.ProvidersFor(infer.RoleEmbedding)
	var embs []store.Embedding
	if len(providers) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		var err error
		embs, err = infer.Embed(ctx, providers[0], req.Model, texts)
		if err != nil {
			writeErr(w, 502, "upstream_error", err.Error())
			return
		}
	}
	if embs == nil {
		for _, t := range texts {
			embs = append(embs, store.HashEmbedding(t))
		}
	}
	data := make([]map[string]any, len(embs))
	for i, e := range embs {
		data[i] = map[string]any{"object": "embedding", "index": i, "embedding": e}
	}
	writeJSON(w, 200, map[string]any{
		"object": "list", "model": req.Model, "data": data,
		"usage": map[string]any{"prompt_tokens": 0, "total_tokens": 0},
	})
}

// ---------- A2A-lite ----------

// agentCard serves /.well-known/agent.json — honest capabilities (no streaming).
func (s *Server) agentCard(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"name":        "cognos",
		"description": "Autonomous cognitive OS on the user's phone: persistent memory graph, cross-chat conversation recall, local Linux, voice, self-forged tools.",
		"url":         "/a2a",
		"version":     "3.1.0",
		"capabilities": map[string]any{
			"streaming":              false,
			"pushNotifications":      false,
			"stateTransitionHistory": true,
		},
		"skills": []map[string]any{
			{"id": "chat", "name": "Chat with memory", "description": "Answer using persistent facts, conversation recall and ingested knowledge."},
			{"id": "agent", "name": "Run agent goal", "description": "Execute a multi-step tool-using goal (plan-approval honored when gated)."},
			{"id": "recall", "name": "Recall conversation", "description": "Retrieve what was said in earlier conversations."},
		},
		"authentication":     map[string]any{"schemes": []string{"bearer"}},
		"defaultInputModes":  []string{"text/plain"},
		"defaultOutputModes": []string{"text/plain"},
	})
}

type a2aReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// a2aHandler: tasks/send + tasks/get (lite — no streaming/push, stated in card).
func (s *Server) a2aHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var req a2aReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	reply := func(result any) {
		m := map[string]any{"jsonrpc": "2.0", "result": result}
		if len(req.ID) > 0 {
			var id any
			_ = json.Unmarshal(req.ID, &id)
			m["id"] = id
		}
		writeJSON(w, 200, m)
	}
	replyErr := func(code int, msg string) {
		m := map[string]any{"jsonrpc": "2.0", "error": map[string]any{"code": code, "message": msg}}
		if len(req.ID) > 0 {
			var id any
			_ = json.Unmarshal(req.ID, &id)
			m["id"] = id
		}
		writeJSON(w, 200, m)
	}
	switch req.Method {
	case "tasks/send":
		var p struct {
			Message struct {
				Parts []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"message"`
			Metadata map[string]any `json:"metadata"`
		}
		_ = json.Unmarshal(req.Params, &p)
		var text strings.Builder
		for _, part := range p.Message.Parts {
			text.WriteString(part.Text)
		}
		goal := strings.TrimSpace(text.String())
		if goal == "" {
			replyErr(-32602, "empty message")
			return
		}
		requireApprove := false
		if p.Metadata != nil {
			if v, ok := p.Metadata["require_approve"].(bool); ok {
				requireApprove = v
			}
		}
		run := s.Agent.StartOpts(goal, "a2a", agent.StartOptions{RequireApprove: requireApprove})
		reply(map[string]any{
			"id":     run.ID,
			"status": map[string]any{"state": a2aState(run.Status)},
			"kind":   "task",
		})
	case "tasks/get":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		run, ok := s.Agent.Get(p.ID)
		if !ok || run == nil {
			replyErr(-32001, "task not found")
			return
		}
		snap := run.Snapshot()
		reply(map[string]any{
			"id":     run.ID,
			"status": map[string]any{"state": a2aState(run.Status)},
			"history": []map[string]any{{
				"role":  "agent",
				"parts": []map[string]any{{"type": "text", "text": fmt.Sprintf("status=%s steps=%v", run.Status, snap["steps"])}},
			}},
			"kind": "task",
		})
	default:
		replyErr(-32601, "method not found (a2a-lite: tasks/send, tasks/get)")
	}
}

func a2aState(cpuStatus string) string {
	switch cpuStatus {
	case "done":
		return "completed"
	case "failed", "cancelled":
		return "failed"
	case "awaiting_approval":
		return "input-required"
	default:
		return "working"
	}
}
