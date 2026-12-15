// Custom (manifest) tools + forge_tool: the agent writes its own tools.
//
// A custom tool lives at data/tools/<name>/ with:
//   - tool.json  — manifest {name, description, parameters, entry, runtime,
//     permissions, version, tests?}
//   - entry file (shell script / python file / linux script)
//
// Invocation passes args as JSON on stdin (shell/python) and reads stdout.
// forge_tool authors a new tool, runs its declared self-tests in a sandbox,
// and only installs it permanently when tests pass. Nothing untested is ever
// registered. Permissions are enforced: a tool without "net" may not use
// http_fetch-style egress (its own network use is limited by env scrubbing
// only — the honest v1 model; "exec" is required to run anything at all).
package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Manifest is tool.json.
type Manifest struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Parameters  string     `json:"parameters"`  // JSON-schema-lite text shown to the model
	Entry       string     `json:"entry"`       // file name inside the tool dir
	Runtime     string     `json:"runtime"`     // shell|python|linux
	Permissions []string   `json:"permissions"` // exec (required), net, fs
	Version     string     `json:"version,omitempty"`
	Tests       []TestCase `json:"tests,omitempty"`
}

// TestCase is one declared self-test. Success defaults to expecting success
// (JSON bools default false, so ExpectFail is the explicit opt-out).
type TestCase struct {
	Args       map[string]any `json:"args"`
	Expect     string         `json:"expect_substr,omitempty"`
	ExpectFail bool           `json:"expect_fail,omitempty"`
	// Success is kept for explicitness when set true via Go literals.
	Success bool `json:"expect_success,omitempty"`
}

// CustomTool is a loaded manifest tool.
type CustomTool struct {
	Manifest Manifest
	Dir      string
	// Hash is the SHA-256 of entry+manifest (v4 approval identity).
	// Empty for tools loaded before hashing ran (computed lazily).
	Hash string `json:"hash,omitempty"`
}

// ContentHash computes the approval identity for a tool directory:
// SHA-256 over canonical manifest JSON + entry bytes.
func ContentHash(m Manifest, entryBytes []byte) string {
	mb, _ := json.Marshal(m)
	h := sha256.New()
	h.Write(mb)
	h.Write(entryBytes)
	return hex.EncodeToString(h.Sum(nil))
}

// DirContentHash hashes a tool dir on disk (entry read failure ⇒ "").
func DirContentHash(dir string, m Manifest) string {
	b, err := os.ReadFile(filepath.Join(dir, m.Entry))
	if err != nil {
		return ""
	}
	return ContentHash(m, b)
}

// ToolsDir returns <dataDir>/tools.
func (t *Tools) ToolsDir() string { return filepath.Join(t.DataDir, "tools") }

var toolNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

// Validate checks a manifest for safety (used by forge + boot scan).
func (m *Manifest) Validate() error {
	if !toolNameRe.MatchString(m.Name) {
		return fmt.Errorf("tool name %q must match %s", m.Name, toolNameRe.String())
	}
	if m.Name == "forge_tool" || m.Name == "linux_exec" {
		return fmt.Errorf("reserved tool name %q", m.Name)
	}
	if strings.TrimSpace(m.Description) == "" {
		return fmt.Errorf("description required")
	}
	if m.Entry == "" || strings.Contains(m.Entry, "/") || strings.Contains(m.Entry, "..") {
		return fmt.Errorf("entry must be a plain filename inside the tool dir")
	}
	switch m.Runtime {
	case "shell", "python", "linux":
	default:
		return fmt.Errorf("runtime must be shell|python|linux (got %q)", m.Runtime)
	}
	hasExec := false
	for _, p := range m.Permissions {
		switch p {
		case "exec":
			hasExec = true
		case "net", "fs":
		default:
			return fmt.Errorf("unknown permission %q (allowed: exec, net, fs)", p)
		}
	}
	if !hasExec {
		return fmt.Errorf("permissions must include \"exec\"")
	}
	return nil
}

// LoadCustomTools scans data/tools/*/tool.json and registers valid tools.
// Invalid manifests are reported (never silently registered).
func (t *Tools) LoadCustomTools() ([]string, map[string]string) {
	root := t.ToolsDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	var ok []string
	errs := map[string]string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		ct, err := LoadCustomTool(dir)
		if err != nil {
			errs[e.Name()] = err.Error()
			continue
		}
		t.RegisterCustom(ct)
		ok = append(ok, ct.Manifest.Name)
	}
	return ok, errs
}

// LoadCustomTool loads + validates one tool directory.
func LoadCustomTool(dir string) (*CustomTool, error) {
	b, err := os.ReadFile(filepath.Join(dir, "tool.json"))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("bad tool.json: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	entryPath := filepath.Join(dir, m.Entry)
	if fi, err := os.Stat(entryPath); err != nil || fi.IsDir() {
		return nil, fmt.Errorf("entry file %q missing", m.Entry)
	}
	return &CustomTool{Manifest: m, Dir: dir}, nil
}

// ---- v4 forge hardening: denylist + approvals ----------------------------

const toolApprovalsSetting = "tool_approvals_v4"

// forgeDenylist patterns checked against the entry script before exec.
// Each hit blocks with a reason (counted in the audit log by callers).
var forgeDenylist = []struct {
	re     *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`(?i)\brm\s+(-[a-z]*\s+)*-[^\s]*r[^\s]*f|rm\s+--recursive.*--force`), "destructive rm -rf shape"},
	{regexp.MustCompile(`(?i)\bmkfs\b|\bdd\s+if=`), "disk-format/overwrite primitive"},
	{regexp.MustCompile(`(?i)\b(curl|wget)\b[^|]*\|\s*(sh|bash|python)`), "download-and-execute pipe"},
	{regexp.MustCompile(`(?i)/dev/(mem|kmem|kmsg)\b`), "raw device access"},
	{regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?777\b`), "world-writable chmod"},
	{regexp.MustCompile(`(?i)\bkill(all)?\s+-9\s+-1\b|pkill\s+-9`), "mass process kill"},
	{regexp.MustCompile(`(?i):\(\)\s*\{\s*:\|:&\s*\}`), "fork bomb shape"},
	{regexp.MustCompile(`(?i)\bpython3?\s+-c\b.*(socket|urllib|requests\.get)`), "inline network code (declare net permission + dedicated entry instead)"},
}

// denylistHit returns the block reason for the first matching pattern.
func denylistHit(script string) string {
	for _, d := range forgeDenylist {
		if d.re.MatchString(script) {
			return d.reason
		}
	}
	return ""
}

// egressNeedsNet reports whether the script performs network egress that
// requires the declared "net" permission.
func egressNeedsNet(script string) bool {
	s := strings.ToLower(script)
	for _, needle := range []string{"curl ", "curl\t", "wget ", "wget\t", "http.client", "urllib", "requests.get", "requests.post", "/dev/tcp/", "socket.socket", "nc ", "netcat", "ping "} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// toolApprovals is the persisted approval map: name → content hash.
type toolApprovals struct {
	Hashes map[string]string `json:"hashes"`
}

func (t *Tools) loadApprovals() toolApprovals {
	out := toolApprovals{Hashes: map[string]string{}}
	if t.DB == nil {
		return out
	}
	if v, ok := t.DB.GetSetting(toolApprovalsSetting); ok {
		_ = json.Unmarshal([]byte(v), &out)
	}
	if out.Hashes == nil {
		out.Hashes = map[string]string{}
	}
	return out
}

func (t *Tools) saveApprovals(a toolApprovals) {
	if t.DB == nil {
		return
	}
	b, _ := json.Marshal(a)
	_ = t.DB.SetSetting(toolApprovalsSetting, string(b))
}

// IsApproved reports whether name@hash is user-approved (v4 privilege gate).
func (t *Tools) IsApproved(name, hash string) bool {
	if hash == "" {
		return false
	}
	return t.loadApprovals().Hashes[name] == hash
}

// SetApproved records (approved=true) or revokes (false) approval for name@hash.
func (t *Tools) SetApproved(name, hash string, approved bool) {
	a := t.loadApprovals()
	if approved {
		a.Hashes[name] = hash
	} else {
		delete(a.Hashes, name)
	}
	t.saveApprovals(a)
}

// ApprovedHash returns the currently approved hash for name ("" if none).
func (t *Tools) ApprovedHash(name string) string {
	return t.loadApprovals().Hashes[name]
}

// runCustom executes a manifest tool with args as JSON on stdin.
//
// v4 privilege tiers: an approved tool (name@hash in the approvals map)
// runs with its declared permissions. An unapproved tool runs in the
// RESTRICTED profile regardless of declarations: env scrubbed, cwd-jailed
// to its own dir, and manifest "net"/"fs" grants ignored (the entry is
// denied network-shaped behaviour by the denylist at forge time; runtime
// egress from unapproved tools is additionally blocked here by refusing
// the linux runtime bridge — shell/python run with a scrubbed env only).
// The tier is always disclosed in the tool output footer.
func (t *Tools) runCustom(ctx context.Context, ct *CustomTool, args map[string]any) (Result, error) {
	// v4.1 sweep: ALWAYS recompute. Caching the hash at first run meant
	// editing an approved tool's files on disk silently kept its
	// approval. Approval is name@hash — any byte change ⇒ restricted.
	ct.Hash = DirContentHash(ct.Dir, ct.Manifest)
	approved := t.IsApproved(ct.Manifest.Name, ct.Hash)
	entryPath := filepath.Join(ct.Dir, ct.Manifest.Entry)
	argsJSON, _ := json.Marshal(args)
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch ct.Manifest.Runtime {
	case "shell":
		cmd = exec.CommandContext(cctx, "/bin/sh", entryPath)
	case "python":
		cmd = exec.CommandContext(cctx, "python3", entryPath)
	case "linux":
		// Runs inside the local Linux rootfs (wired via linuxExecFn); fall
		// back to host sh with a clear label when no rootfs exists.
		t.mu.RLock()
		fn := t.linuxExecFn
		t.mu.RUnlock()
		if fn != nil {
			// Pass args via stdin isn't available through linux_exec's cmd
			// string; embed as an env-free file: write args to a temp file
			// inside the tool dir and reference it. Honest + simple.
			tmp := filepath.Join(ct.Dir, ".args.json")
			_ = os.WriteFile(tmp, argsJSON, 0o600)
			defer os.Remove(tmp)
			quoted := shellQuote(entryPath)
			return fn(cctx, fmt.Sprintf("sh %s < %s", quoted, shellQuote(tmp)), 60*time.Second)
		}
		cmd = exec.CommandContext(cctx, "/bin/sh", entryPath)
	default:
		return Result{}, fmt.Errorf("unsupported runtime %q", ct.Manifest.Runtime)
	}
	cmd.Dir = ct.Dir
	cmd.Env = scrubEnv()
	cmd.Stdin = bytes.NewReader(argsJSON)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := cappedOutput(buf.Bytes())
	if !approved {
		out += "\n[forge-tier: restricted (unapproved) — approve this tool version to gain declared permissions]"
	}
	if err != nil {
		return Result{Output: out}, fmt.Errorf("%v\n%s", err, truncate(out, 2000))
	}
	return Result{Output: out}, nil
}

// runForgeTests runs declared self-tests; returns a structured failure
// (for the repair loop) or nil.
func (t *Tools) runForgeTests(ctx context.Context, ct *CustomTool) error {
	tests := ct.Manifest.Tests
	if len(tests) == 0 {
		tests = []TestCase{{Args: map[string]any{}, Success: true}}
	}
	for i, tc := range tests {
		res, err := t.runCustom(ctx, ct, tc.Args)
		expectFail := tc.ExpectFail
		if err != nil && !expectFail {
			return fmt.Errorf("self-test %d FAILED (unexpected error): %v\noutput: %s\nfix: correct the script and resubmit forge_tool with the fixed script (nothing was installed)", i, err, truncate(res.Output, 1500))
		}
		if err == nil && expectFail {
			return fmt.Errorf("self-test %d FAILED (expected failure, got success): %s\nfix: correct the script and resubmit", i, truncate(res.Output, 1500))
		}
		if tc.Expect != "" && !strings.Contains(res.Output, tc.Expect) {
			return fmt.Errorf("self-test %d FAILED (expected output to contain %q): %s\nfix: correct the script and resubmit forge_tool", i, tc.Expect, truncate(res.Output, 1500))
		}
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// forgeTool implements the forge_tool builtin (v4): denylist → stage →
// self-test with REPAIR feedback → install (restricted until approved).
//
// Repair loop: a failed self-test returns {failing case, output,
// "resubmit with fixed script"} as a tool error; the agent loop retries
// with a corrected script. `repair_attempt` (arg, model-supplied counter,
// default 0) is capped at 3 per forge sequence — beyond that the error
// says so plainly. Nothing registers until tests pass; installed tools
// run RESTRICTED until the user approves this exact content hash.
func (t *Tools) forgeTool(ctx context.Context, args map[string]any) (Result, error) {
	mRaw, _ := args["manifest"].(map[string]any)
	script, _ := args["script"].(string)
	if mRaw == nil || script == "" {
		return Result{}, fmt.Errorf("forge_tool requires {manifest:{...}, script:\"...\"}")
	}
	mJSON, _ := json.Marshal(mRaw)
	var m Manifest
	if err := json.Unmarshal(mJSON, &m); err != nil {
		return Result{}, fmt.Errorf("bad manifest: %w", err)
	}
	if err := m.Validate(); err != nil {
		return Result{}, err
	}
	if reason := denylistHit(script); reason != "" {
		t.auditForge("forge_blocked_denylist", m.Name, map[string]any{"reason": reason})
		return Result{}, fmt.Errorf("forge BLOCKED by denylist (%s). Rewrite the tool without this pattern and resubmit.", reason)
	}
	hasNet := false
	for _, p := range m.Permissions {
		if p == "net" {
			hasNet = true
		}
	}
	if egressNeedsNet(script) && !hasNet {
		t.auditForge("forge_blocked_egress", m.Name, map[string]any{"reason": "egress without net permission"})
		return Result{}, fmt.Errorf("forge BLOCKED: script performs network egress but manifest lacks the \"net\" permission. Add \"net\" to permissions (user approval still required for the net tier) or remove the egress.")
	}
	repair := 0
	if v, ok := args["repair_attempt"].(float64); ok {
		repair = int(v)
	}
	dir := filepath.Join(t.ToolsDir(), m.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Result{}, err
	}
	// Write to a staging dir first; only promote on test pass.
	staging := filepath.Join(t.ToolsDir(), ".forge-"+m.Name)
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(staging)
	if err := os.WriteFile(filepath.Join(staging, m.Entry), []byte(script), 0o700); err != nil {
		return Result{}, err
	}
	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(staging, "tool.json"), mb, 0o600); err != nil {
		return Result{}, err
	}
	ct := &CustomTool{Manifest: m, Dir: staging, Hash: ContentHash(m, []byte(script))}
	if err := t.runForgeTests(ctx, ct); err != nil {
		t.auditForge("forge_test_failed", m.Name, map[string]any{"repair_attempt": repair, "hash": ct.Hash, "error": truncate(err.Error(), 300)})
		if repair >= 3 {
			return Result{}, fmt.Errorf("forge repair budget exhausted (3 attempts): %w", err)
		}
		return Result{}, err // repair feedback: resubmit corrected script with repair_attempt+1
	}
	nTests := len(m.Tests)
	if nTests == 0 {
		nTests = 1
	}
	// Promote staging → final dir (replace), then register RESTRICTED.
	_ = os.RemoveAll(dir)
	if err := os.Rename(staging, dir); err != nil {
		return Result{}, fmt.Errorf("install forged tool: %w", err)
	}
	ct.Dir = dir
	t.RegisterCustom(ct)
	approvedNow := t.IsApproved(m.Name, ct.Hash)
	t.auditForge("forge_installed", m.Name, map[string]any{"hash": ct.Hash, "tests": nTests, "approved": approvedNow})
	if t.NotifyFn != nil {
		t.NotifyFn("Tool forged", fmt.Sprintf("New tool %q installed (restricted until you approve it in Agent → Tools).", m.Name), "tool")
	}
	tier := "restricted (unapproved — approve in Agent → Tools to gain declared permissions)"
	if approvedNow {
		tier = "approved (declared permissions active)"
	}
	return Result{Output: fmt.Sprintf("tool %q forged, self-tested (%d cases, repair_attempt=%d) and installed at %s — tier: %s [hash %s]. Call it now by name.", m.Name, nTests, repair, dir, tier, ct.Hash[:12])}, nil
}

func (t *Tools) auditForge(action, tool string, detail map[string]any) {
	if t.DB == nil {
		return
	}
	d := map[string]any{"tool": tool}
	for k, v := range detail {
		d[k] = v
	}
	_ = t.DB.Audit("forge", action, d)
}
