// MCP server management endpoints.
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cognos/internal/mcp"
	"cognos/internal/store"
)

func (s *Server) mcpServers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		rows, err := s.DB.ListMCPServers()
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		// Enrich with live connection state.
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			out = append(out, map[string]any{
				"id": row.ID, "name": row.Name, "transport": row.Transport,
				"command": row.Command, "url": row.URL, "enabled": row.Enabled,
				"status": row.Status, "connected": s.MCP.Connected(row.ID),
				"last_error": row.LastError, "created_at": row.CreatedAt,
			})
		}
		writeJSON(w, 200, out)
	case "POST":
		var body struct {
			Name      string            `json:"name"`
			Transport string            `json:"transport"`
			Command   string            `json:"command"`
			Args      []string          `json:"args"`
			URL       string            `json:"url"`
			Env       map[string]string `json:"env"`
			Enabled   *bool             `json:"enabled"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		if strings.TrimSpace(body.Name) == "" {
			writeErr(w, 400, "missing_name", "name required")
			return
		}
		if body.Transport == "" {
			body.Transport = "stdio"
		}
		if body.Transport == "stdio" && body.Command == "" {
			writeErr(w, 400, "missing_command", "command required for stdio transport")
			return
		}
		if body.Transport == "http" && body.URL == "" {
			writeErr(w, 400, "missing_url", "url required for http transport")
			return
		}
		argsJSON, _ := json.Marshal(body.Args)
		envJSON, _ := json.Marshal(body.Env)
		enabled := true
		if body.Enabled != nil {
			enabled = *body.Enabled
		}
		id, err := s.DB.UpsertMCPServer(store.MCPServerRecord{
			Name: body.Name, Transport: body.Transport, Command: body.Command,
			ArgsJSON: string(argsJSON), URL: body.URL, EnvJSON: string(envJSON), Enabled: enabled,
		})
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("mcp_upsert", map[string]any{"id": id, "name": body.Name, "transport": body.Transport})
		writeJSON(w, 201, map[string]any{"id": id, "name": body.Name})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

func (s *Server) mcpServerItem(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 5 {
		writeErr(w, 404, "not_found", "mcp server id required")
		return
	}
	id, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "mcp server id must be numeric")
		return
	}
	action := ""
	if len(parts) >= 6 {
		action = parts[5]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch {
	case r.Method == "DELETE":
		s.MCP.Disconnect(id)
		if err := s.DB.DeleteMCPServer(id); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("mcp_delete", map[string]any{"id": id})
		writeJSON(w, 200, map[string]any{"deleted": true})
	case r.Method == "POST" && action == "connect":
		defs, err := s.MCP.Connect(ctx, id)
		if err != nil {
			writeJSON(w, 200, map[string]any{"connected": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"connected": true, "tools": defs})
	case r.Method == "POST" && action == "disconnect":
		s.MCP.Disconnect(id)
		writeJSON(w, 200, map[string]any{"connected": false})
	case r.Method == "POST" && action == "test":
		defs, err := s.MCP.Connect(ctx, id)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		// Leave connected (test = connect + list proved).
		writeJSON(w, 200, map[string]any{"ok": true, "tool_count": len(defs), "tools": defs})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

func (s *Server) mcpPresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	writeJSON(w, 200, mcp.Presets())
}
