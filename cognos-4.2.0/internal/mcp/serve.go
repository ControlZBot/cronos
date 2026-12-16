// MCP server mode (`cognos mcp-serve`): exposes cognos's memory, graph and
// agent engine to external MCP hosts (Claude Desktop, Cursor, …) over stdio.
// It boots the same stack as the daemon (DB, router, memory, agent) but
// speaks MCP JSON-RPC instead of HTTP. The bundled reference server
// (mcp-ref, shell/files) remains available separately.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"cognos/internal/device"
	"cognos/internal/memory"
	"cognos/internal/store"
)

// ServeDeps are the engines mcp-serve exposes.
type ServeDeps struct {
	DB      *store.DB
	Mem     *memory.Service
	Device  *device.Bridge
	RunGoal func(goal string, requireApprove bool) (id, state string)
	// EmbedderFn/ActiveTagFn (v3.9): real query embedder when configured.
	EmbedderFn  func(string) (store.Embedding, error)
	ActiveTagFn func() string
}

type serveTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"inputSchema"`
}

func serveTools() []serveTool {
	obj := func(props map[string]any, req ...string) any {
		m := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	str := map[string]any{"type": "string"}
	return []serveTool{
		{
			Name:        "cognos_memory_search",
			Description: "Hybrid search (BM25+dense) over cognos's vault: ingested documents AND past conversations. Returns chunk text with provenance.",
			InputSchema: obj(map[string]any{"query": str, "limit": map[string]any{"type": "integer"}}, "query"),
		},
		{
			Name:        "cognos_facts",
			Description: "List active memory-graph facts (subject predicate object), optionally filtered by subject substring.",
			InputSchema: obj(map[string]any{"subject": str, "limit": map[string]any{"type": "integer"}}),
		},
		{
			Name:        "cognos_device_info",
			Description: "Live device telemetry (battery/thermal/memory/cpu) as the daemon sees it — unknowns reported honestly.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "cognos_run_goal",
			Description: "Start an autonomous agent run toward a goal (tools, memory, local Linux). Returns run id; poll cognos_run_status.",
			InputSchema: obj(map[string]any{"goal": str, "require_approve": map[string]any{"type": "boolean"}}, "goal"),
		},
		{
			Name:        "cognos_run_status",
			Description: "Status + step log of an agent run started via cognos_run_goal.",
			InputSchema: obj(map[string]any{"id": str}, "id"),
		},
	}
}

type serveReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RunServe serves MCP over stdin/stdout until EOF.
func RunServe(deps ServeDeps) int {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	enc := json.NewEncoder(out)
	for {
		line, err := in.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			handleServeLine(line, deps, enc)
			_ = out.Flush()
		}
		if err != nil {
			return 0
		}
	}
}

func handleServeLine(line []byte, deps ServeDeps, enc *json.Encoder) {
	var req serveReq
	if err := json.Unmarshal(line, &req); err != nil {
		return
	}
	reply := func(result any) {
		m := map[string]any{"jsonrpc": "2.0", "result": result}
		if len(req.ID) > 0 {
			var id any
			_ = json.Unmarshal(req.ID, &id)
			m["id"] = id
		}
		_ = enc.Encode(m)
	}
	replyErr := func(code int, msg string) {
		m := map[string]any{"jsonrpc": "2.0", "error": map[string]any{"code": code, "message": msg}}
		if len(req.ID) > 0 {
			var id any
			_ = json.Unmarshal(req.ID, &id)
			m["id"] = id
		}
		_ = enc.Encode(m)
	}
	textResult := func(text string) map[string]any {
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": false}
	}
	switch req.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "cognos", "version": "3.1.0"},
		})
	case "tools/list":
		reply(map[string]any{"tools": serveTools()})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		getStr := func(k string) string {
			if v, ok := p.Arguments[k].(string); ok {
				return v
			}
			return ""
		}
		getInt := func(k string, def int) int {
			if v, ok := p.Arguments[k].(float64); ok {
				return int(v)
			}
			return def
		}
		switch p.Name {
		case "cognos_memory_search":
			q := getStr("query")
			limit := getInt("limit", 6)
			hits, _, err := deps.DB.SearchHybridWithEmbedder(q, limit, 60, deps.EmbedderFn, func() string {
				if deps.ActiveTagFn != nil {
					return deps.ActiveTagFn()
				}
				return ""
			}())
			if err != nil {
				replyErr(-32000, err.Error())
				return
			}
			var b strings.Builder
			for _, h := range hits {
				prov := h.Source
				if h.EpisodeID > 0 {
					sess, when, _ := deps.DB.EpisodeProvenance(h.EpisodeID)
					prov = fmt.Sprintf("conversation session #%d %s episode #%d", sess, when, h.EpisodeID)
				}
				fmt.Fprintf(&b, "- [%s] %s\n", prov, h.Text)
			}
			if b.Len() == 0 {
				reply(textResult("(no hits)"))
			} else {
				reply(textResult(b.String()))
			}
		case "cognos_facts":
			limit := getInt("limit", 40)
			rels, err := deps.DB.ActiveRelationsFiltered(getStr("subject"), "", limit)
			if err != nil {
				replyErr(-32000, err.Error())
				return
			}
			var b strings.Builder
			for _, r := range rels {
				fmt.Fprintf(&b, "- %s %s %s (conf %.2f)\n", r.Subject, r.Predicate, r.Object, r.Confidence)
			}
			if b.Len() == 0 {
				reply(textResult("(no facts)"))
			} else {
				reply(textResult(b.String()))
			}
		case "cognos_device_info":
			snap := deps.Device.Snapshot(context.Background(), "")
			b, _ := json.MarshalIndent(snap, "", "  ")
			reply(textResult(string(b)))
		case "cognos_run_goal":
			goal := getStr("goal")
			if goal == "" {
				replyErr(-32602, "goal required")
				return
			}
			reqApprove := false
			if v, ok := p.Arguments["require_approve"].(bool); ok {
				reqApprove = v
			}
			id, state := deps.RunGoal(goal, reqApprove)
			reply(textResult(fmt.Sprintf("run %s started (state=%s)", id, state)))
		case "cognos_run_status":
			id := getStr("id")
			reply(textResult(fmt.Sprintf("run %s: poll via the cognos UI or /api/v1/runs/%s (mcp-serve holds no run store)", id, id)))
		default:
			replyErr(-32601, "unknown tool: "+p.Name)
		}
	case "ping":
		reply(map[string]any{})
	default:
		// Notifications (no id) are silently accepted; unknown calls error.
		if len(req.ID) == 0 {
			return
		}
		replyErr(-32601, "method not found: "+req.Method)
	}
}
