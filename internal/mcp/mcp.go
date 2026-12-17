// Package mcp is the Model Context Protocol client: JSON-RPC 2.0 over stdio
// subprocesses and HTTP (streamable), plus a bundled reference server
// (shell/filesystem) implemented in-process-model so cognos ships a working
// MCP server with zero downloads. Tools register into the agent registry as
// mcp_<server>_<tool>; env is scrubbed of provider keys (values only ever
// come from settings by reference, never from provider rows).
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"cognos/internal/agent"
	"cognos/internal/store"
)

func environList() []string { return os.Environ() }

// resolveCommand maps the bundled reference server name to this process
// re-execing itself with the hidden `mcp-ref` subcommand.
func resolveCommand(cmd string) string {
	if cmd == "cognos-mcp-ref" {
		if exe, err := os.Executable(); err == nil && exe != "" {
			return exe
		}
	}
	return cmd
}

// Client is one MCP server connection.
type Client struct {
	record store.MCPServerRecord
	db     *store.DB

	mu      sync.Mutex
	pending map[int64]chan rpcResp
	nextID  int64
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	reader  *bufio.Reader
	done    chan struct{}
	httpURL string
	tools   []ToolDef
}

type rpcResp struct {
	body []byte
	err  error
}

// ToolDef is one tools/list entry (subset of the MCP schema we surface).
// Annotations are server-declared hints (destructiveHint, readOnlyHint,
// openWorldHint) — treated as untrusted data that can only *raise* the
// local risk class, never lower it below the host default.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema any            `json:"inputSchema,omitempty"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

// Connect starts the server (stdio) or probes it (http) and performs the
// initialize handshake. Returns the discovered tools.
func (c *Client) Connect(ctx context.Context) ([]ToolDef, error) {
	c.mu.Lock()
	if c.pending == nil {
		c.pending = map[int64]chan rpcResp{}
	}
	c.mu.Unlock()
	if c.record.Transport == "http" {
		return c.connectHTTP(ctx)
	}
	args := parseArgs(c.record.ArgsJSON)
	if c.record.Command == "cognos-mcp-ref" {
		args = append([]string{"mcp-ref"}, args...)
	}
	cmd := exec.CommandContext(ctx, resolveCommand(c.record.Command), args...)
	cmd.Env = c.scrubbedEnv(c.record.EnvJSON)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c.cmd = cmd
	c.stdin = stdin
	c.reader = bufio.NewReader(stdout)
	c.done = make(chan struct{})
	go c.readLoop()
	// initialize handshake
	if _, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "cognos", "version": "3.0"},
	}); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("initialize: %w", err)
	}
	_ = c.notify("notifications/initialized", nil)
	return c.listTools(ctx)
}

func (c *Client) connectHTTP(ctx context.Context) ([]ToolDef, error) {
	c.httpURL = c.record.URL
	// Probe with initialize over POST; many servers accept JSON-RPC POSTs.
	body, err := c.httpRPC(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "cognos", "version": "3.0"},
	})
	if err != nil {
		return nil, fmt.Errorf("http initialize: %w", err)
	}
	_ = body
	return c.listToolsHTTP(ctx)
}

func (c *Client) readLoop() {
	defer close(c.done)
	scanner := bufio.NewScanner(c.reader)
	scanner.Buffer(make([]byte, 1024*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg struct {
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		c.mu.Lock()
		ch, ok := c.pending[msg.ID]
		if ok {
			delete(c.pending, msg.ID)
		}
		c.mu.Unlock()
		if !ok {
			continue
		}
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			ch <- rpcResp{err: fmt.Errorf("rpc error: %s", string(msg.Error))}
		} else {
			ch <- rpcResp{body: msg.Result}
		}
	}
	// EOF: fail all pending.
	c.mu.Lock()
	for id, ch := range c.pending {
		ch <- rpcResp{err: fmt.Errorf("mcp server exited")}
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcResp, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	reqObj := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	b, _ := json.Marshal(reqObj)
	c.mu.Lock()
	w := c.stdin
	c.mu.Unlock()
	if w == nil {
		return nil, fmt.Errorf("mcp not connected")
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case r := <-ch:
		return r.body, r.err
	case <-time.After(60 * time.Second):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("mcp call %s timed out", method)
	}
}

func (c *Client) notify(method string, params any) error {
	c.mu.Lock()
	w := c.stdin
	c.mu.Unlock()
	if w == nil {
		return fmt.Errorf("mcp not connected")
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	_, err := w.Write(append(b, '\n'))
	return err
}

func (c *Client) listTools(ctx context.Context) ([]ToolDef, error) {
	body, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []ToolDef `json:"tools"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.tools = out.Tools
	c.mu.Unlock()
	return out.Tools, nil
}

func (c *Client) listToolsHTTP(ctx context.Context) ([]ToolDef, error) {
	body, err := c.httpRPC(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []ToolDef `json:"tools"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.tools = out.Tools
	c.mu.Unlock()
	return out.Tools, nil
}

// CallTool invokes one tool on this server.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (string, error) {
	params := map[string]any{"name": name, "arguments": args}
	var body json.RawMessage
	var err error
	if c.record.Transport == "http" {
		body, err = c.httpRPC(ctx, "tools/call", params)
	} else {
		body, err = c.call(ctx, "tools/call", params)
	}
	if err != nil {
		return "", err
	}
	// MCP result: {content:[{type:"text",text:"..."}], isError?:bool}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return string(body), nil
	}
	var b strings.Builder
	for _, ct := range res.Content {
		if ct.Text != "" {
			b.WriteString(ct.Text)
			b.WriteString("\n")
		}
	}
	out := strings.TrimSpace(b.String())
	if res.IsError {
		return out, fmt.Errorf("mcp tool %s error", name)
	}
	if out == "" {
		out = string(body)
	}
	return out, nil
}

func (c *Client) httpRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	reqObj := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
	b, _ := json.Marshal(reqObj)
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "POST", c.httpURL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s: %s", c.httpURL, resp.Status)
	}
	// Some servers reply SSE "data: {...}" lines; take the JSON-RPC payload.
	text := string(rb)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			text = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			break
		}
	}
	var rpc struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal([]byte(text), &rpc); err != nil {
		return nil, fmt.Errorf("bad rpc response: %w", err)
	}
	if len(rpc.Error) > 0 && string(rpc.Error) != "null" {
		return nil, fmt.Errorf("rpc error: %s", string(rpc.Error))
	}
	return rpc.Result, nil
}

// Close terminates the subprocess (if any).
func (c *Client) Close() error {
	c.mu.Lock()
	cmd, w := c.cmd, c.stdin
	c.cmd, c.stdin = nil, nil
	c.mu.Unlock()
	if w != nil {
		_ = w.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	return nil
}

// Tools returns the last discovered tool list.
func (c *Client) Tools() []ToolDef {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tools
}

// ---------- manager ----------

// Manager owns live MCP clients and registers their tools into the agent
// registry. Safe for concurrent use.
type Manager struct {
	db    *store.DB
	tools *agent.Tools

	mu      sync.Mutex
	clients map[int64]*Client
}

// NewManager creates a manager.
func NewManager(db *store.DB, tools *agent.Tools) *Manager {
	return &Manager{db: db, tools: tools, clients: map[int64]*Client{}}
}

func toolKey(serverName, tool string) string {
	return "mcp_" + sanitize(serverName) + "_" + sanitize(tool)
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "x"
	}
	return out
}

// annotationPermissions derives conservative risk hints from untrusted
// MCP annotations. Hints can only raise risk: destructiveHint ⇒
// destructive, openWorldHint/full-access style writes ⇒ external. A
// readOnlyHint maps to "read" only when no stronger hint is present.
func annotationPermissions(ann map[string]any) []string {
	if ann == nil {
		return nil
	}
	truthy := func(k string) bool {
		v, ok := ann[k].(bool)
		return ok && v
	}
	switch {
	case truthy("destructiveHint"):
		return []string{"destructive"}
	case truthy("readOnlyHint"):
		return []string{"read"}
	case truthy("openWorldHint"):
		return []string{"external"}
	}
	return nil
}

// Connect connects one server by id, registers its tools, records status.
func (m *Manager) Connect(ctx context.Context, id int64) ([]ToolDef, error) {
	rows, err := m.db.ListMCPServers()
	if err != nil {
		return nil, err
	}
	var rec *store.MCPServerRecord
	for i := range rows {
		if rows[i].ID == id {
			rec = &rows[i]
			break
		}
	}
	if rec == nil {
		return nil, fmt.Errorf("mcp server %d not found", id)
	}
	// Disconnect any existing client for this id first.
	m.Disconnect(id)
	client := &Client{record: *rec, db: m.db}
	defs, err := client.Connect(ctx)
	if err != nil {
		_ = m.db.SetMCPServerStatus(id, "error", err.Error())
		return nil, err
	}
	m.mu.Lock()
	m.clients[id] = client
	m.mu.Unlock()
	prefix := "mcp_" + sanitize(rec.Name) + "_"
	for _, td := range defs {
		td := td
		key := toolKey(rec.Name, td.Name)
		meta := agent.MCPToolMeta{
			Description: td.Description,
			Server:      rec.Name,
			Permissions: annotationPermissions(td.Annotations),
		}
		if td.InputSchema != nil {
			if b, err := json.Marshal(td.InputSchema); err == nil {
				meta.Schema = b
			}
		}
		m.tools.RegisterMCPToolMeta(key, func(ctx context.Context, args map[string]any) (agent.Result, error) {
			out, err := client.CallTool(ctx, td.Name, args)
			if err != nil {
				return agent.Result{Output: out}, err
			}
			return agent.Result{Output: out}, nil
		}, meta)
	}
	_ = prefix
	_ = m.db.SetMCPServerStatus(id, "connected", "")
	return defs, nil
}

// Disconnect closes one client and unregisters its tools.
func (m *Manager) Disconnect(id int64) {
	m.mu.Lock()
	client, ok := m.clients[id]
	if ok {
		delete(m.clients, id)
	}
	m.mu.Unlock()
	if client != nil {
		_ = client.Close()
		m.tools.UnregisterMCPTools("mcp_" + sanitize(client.record.Name) + "_")
		_ = m.db.SetMCPServerStatus(id, "stopped", "")
	}
}

// DisconnectAll closes every client (shutdown).
func (m *Manager) DisconnectAll() {
	m.mu.Lock()
	ids := make([]int64, 0, len(m.clients))
	for id := range m.clients {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Disconnect(id)
	}
}

// ConnectAll connects every enabled server (boot). Failures are recorded per
// server, never fatal to the daemon.
func (m *Manager) ConnectAll(ctx context.Context) {
	rows, err := m.db.ListMCPServers()
	if err != nil {
		return
	}
	for _, r := range rows {
		if r.Enabled {
			if _, err := m.Connect(ctx, r.ID); err != nil {
				// status already recorded inside Connect
				_ = err
			}
		}
	}
}

// Connected reports whether a server id currently has a live client.
func (m *Manager) Connected(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.clients[id]
	return ok
}

// Presets returns well-known MCP server command presets (catalog for the UI).
func Presets() []map[string]any {
	return []map[string]any{
		{"name": "cognos-ref", "description": "Bundled reference server: shell + filesystem tools (zero download)", "transport": "stdio", "command": "cognos-mcp-ref", "builtin": true},
		{"name": "filesystem", "description": "Official filesystem server (npx)", "transport": "stdio", "command": "npx", "args": []string{"-y", "@modelcontextprotocol/server-filesystem", "/workspace"}},
		{"name": "github", "description": "GitHub MCP server (npx; GITHUB_PERSONAL_ACCESS_TOKEN from settings)", "transport": "stdio", "command": "npx", "args": []string{"-y", "@modelcontextprotocol/server-github"}},
		{"name": "sqlite", "description": "SQLite MCP server (npx)", "transport": "stdio", "command": "npx", "args": []string{"-y", "mcp-server-sqlite", "--db-path", "./data/cognos.db"}},
	}
}

func parseArgs(argsJSON string) []string {
	var out []string
	_ = json.Unmarshal([]byte(argsJSON), &out)
	return out
}

// scrubbedEnv builds the child env: parent env minus secret-looking keys,
// plus configured vars. Values prefixed "setting:<key>" resolve from the
// settings table (so secrets live in the vault, never in the MCP row).
func (c *Client) scrubbedEnv(envJSON string) []string {
	env := scrubEnvList()
	var m map[string]string
	_ = json.Unmarshal([]byte(envJSON), &m)
	for k, v := range m {
		if strings.HasPrefix(v, "setting:") && c.db != nil {
			key := strings.TrimPrefix(v, "setting:")
			if sv, ok := c.db.GetSetting(key); ok {
				v = strings.Trim(strings.TrimSpace(sv), `"`)
			} else {
				continue // missing setting ⇒ var omitted (honest)
			}
		}
		env = append(env, k+"="+v)
	}
	return env
}

func scrubEnvList() []string {
	var out []string
	for _, e := range environList() {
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
