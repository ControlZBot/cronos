// Bundled reference MCP server (stdio): shell_exec + read_file + write_file +
// list_dir, jailed to the data dir + workspace. Ships inside the cognos
// binary (`cognos mcp-ref`) so MCP works with zero downloads. This is a real
// JSON-RPC server, not a stub — the same code path external servers use.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// RunRefServer serves MCP over stdin/stdout until EOF.
func RunRefServer(dataDir string) int {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	enc := json.NewEncoder(out)
	for {
		line, err := in.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			handleRefLine(line, dataDir, enc)
			_ = out.Flush()
		}
		if err != nil {
			return 0
		}
	}
}

type refReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func handleRefLine(line []byte, dataDir string, enc *json.Encoder) {
	var req refReq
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
	switch req.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "cognos-ref", "version": "3.0.0"},
		})
	case "notifications/initialized", "ping":
		if req.Method == "ping" {
			reply(map[string]any{})
		}
	case "tools/list":
		reply(map[string]any{"tools": refTools()})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		text, isErr := refCall(dataDir, p.Name, p.Arguments)
		result := map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		}
		if isErr {
			result["isError"] = true
		}
		reply(result)
	default:
		if len(req.ID) > 0 {
			replyErr(-32601, "method not found: "+req.Method)
		}
	}
}

func refTools() []ToolDef {
	schema := func(props string) any {
		var m map[string]any
		_ = json.Unmarshal([]byte(`{"type":"object","properties":{`+props+`}}`), &m)
		return m
	}
	return []ToolDef{
		{Name: "shell_exec", Description: "run a shell command (jailed cwd)", InputSchema: schema(`"cmd":{"type":"string"},"timeout_s":{"type":"number"}`)},
		{Name: "read_file", Description: "read a text file (≤128KB)", InputSchema: schema(`"path":{"type":"string"}`)},
		{Name: "write_file", Description: "write a text file (≤1MB)", InputSchema: schema(`"path":{"type":"string"},"content":{"type":"string"}`)},
		{Name: "list_dir", Description: "list a directory", InputSchema: schema(`"path":{"type":"string"}`)},
	}
}

func refCall(dataDir, name string, args map[string]any) (string, bool) {
	str := func(k string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return ""
	}
	switch name {
	case "shell_exec":
		cmdStr := str("cmd")
		if cmdStr == "" {
			return "cmd required", true
		}
		timeout := 30 * time.Second
		if v, ok := args["timeout_s"].(float64); ok && v > 0 {
			timeout = time.Duration(v) * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		c := exec.CommandContext(ctx, "/bin/sh", "-c", cmdStr)
		c.Dir = jail(dataDir, "")
		c.Env = scrubEnvRef()
		out, err := c.CombinedOutput()
		s := string(out)
		if len(s) > 65536 {
			s = s[:65536] + "…[truncated]"
		}
		if err != nil {
			return fmt.Sprintf("%v\n%s", err, s), true
		}
		return s, false
	case "read_file":
		p := jail(dataDir, str("path"))
		b, err := os.ReadFile(p)
		if err != nil {
			return err.Error(), true
		}
		if len(b) > 128*1024 {
			b = b[:128*1024]
		}
		return string(b), false
	case "write_file":
		p := jail(dataDir, str("path"))
		content := str("content")
		if len(content) > 1<<20 {
			return "content too large (1MB max)", true
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err.Error(), true
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("wrote %d bytes to %s", len(content), p), false
	case "list_dir":
		p := jail(dataDir, str("path"))
		ents, err := os.ReadDir(p)
		if err != nil {
			return err.Error(), true
		}
		var b strings.Builder
		for _, e := range ents {
			kind := "file"
			if e.IsDir() {
				kind = "dir"
			}
			fmt.Fprintf(&b, "%s %s\n", kind, e.Name())
		}
		return b.String(), false
	default:
		return "unknown ref tool " + name, true
	}
}

func jail(dataDir, p string) string {
	if p == "" {
		return dataDir
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return dataDir
	}
	for _, root := range []string{dataDir, "/workspace"} {
		ra, _ := filepath.Abs(root)
		if rel, err := filepath.Rel(ra, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return abs
		}
	}
	return dataDir
}

func scrubEnvRef() []string {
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
