package linuxenv

// v4 persistent sessions: named stateful shells. Implementation honesty:
// proot/chroot give process isolation per Exec call, so true interactive
// PTY state across calls does not exist under proot. Instead each session
// keeps (a) exported vars + cwd in a state file INSIDE the rootfs and
// (b) a rolling output log — Exec calls source the state, run, and save it
// back. Variables, cwd, and files persist (builds/REPL patterns work);
// background processes started with & survive as orphans owned by init
// (labelled, killable by name/pidfile). No fake PTY claims.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var sessionNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// SessionInfo is the public session readout.
type SessionInfo struct {
	Name       string `json:"name"`
	CreatedAt  string `json:"created_at"`
	LastUsed   string `json:"last_used"`
	Scrollback int    `json:"scrollback_chars"`
	Mode       string `json:"mode"`
}

// SessionManager owns named sessions for one Env. All managers for an
// Env share the Env's session lock (see Env.Sessions), so concurrent
// API + agent calls cannot corrupt a session's state file.
type SessionManager struct {
	Env *Env
	mu  *sync.Mutex
}

func (m *SessionManager) lock() *sync.Mutex {
	if m.mu != nil {
		return m.mu
	}
	// Zero-value manager (constructed directly in tests): fall back to
	// the Env-level lock.
	return &m.Env.sessionsMu
}

func (e *Env) sessionDir() string { return filepath.Join(e.DataDir, "linux", "sessions") }

func (e *Env) sessionStatePath(name string) string {
	return filepath.Join(e.sessionDir(), name+".state.sh")
}
func (e *Env) sessionLogPath(name string) string {
	return filepath.Join(e.sessionDir(), name+".log")
}
func (e *Env) sessionMetaPath(name string) string {
	return filepath.Join(e.sessionDir(), name+".meta")
}

// Sessions returns the manager (dir-backed). Every manager for this
// Env shares one lock, so state files can't be torn by concurrent
// execs from the API and the agent kernel.
func (e *Env) Sessions() *SessionManager {
	return &SessionManager{Env: e, mu: &e.sessionsMu}
}

func (e *Env) sessionCwdPath(name string) string {
	return filepath.Join(e.sessionDir(), name+".cwd")
}

// sessionStateSafe reports whether a session state fragment looks like
// repeatable shell state: no binary/null bytes, at most 64 KiB, and
// every line is blank, a comment, or state the Exec wrapper itself can
// produce. Quoted strings may contain anything except NUL (export -p
// escapes values with single quotes), so metachar checks run only
// outside quotes — values with spaces/semicolons survive, command
// substitution outside quotes is rejected. Anything else ⇒ reset.
func sessionStateSafe(s string) bool {
	if strings.ContainsRune(s, 0) || len(s) > 64*1024 {
		return false
	}
	for _, line := range strings.Split(s, "\n") {
		if !sessionLineSafe(line) {
			return false
		}
	}
	return true
}

func sessionLineSafe(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") || t == "pwd" {
		return true
	}
	// Strip the recognized prefixes, then require the remainder to be
	// assignment-shaped (FOO=... / FOO+=...) with metachars only inside
	// quotes.
	rest := t
	for _, p := range []string{"export ", "declare ", "local ", "readonly ", "cd "} {
		if strings.HasPrefix(rest, p) {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, p))
			break
		}
	}
	i := strings.Index(rest, "=")
	if i <= 0 {
		return false
	}
	key := strings.TrimSuffix(rest[:i], "+")
	if key == "" {
		return false
	}
	for _, c := range key {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	// Scan the value outside quotes for shell metachars.
	return !hasUnquotedShellMeta(rest[i+1:])
}

func hasUnquotedShellMeta(s string) bool {
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case ';', '&', '|', '`', '<', '>':
			return true
		case '$':
			if i+1 < len(s) && s[i+1] == '(' {
				return true
			}
		}
	}
	return false
}

// validSessionName guards names (path safety).
func validSessionName(name string) error {
	if !sessionNameRe.MatchString(name) {
		return fmt.Errorf("invalid session name %q (lowercase letters, digits, _ -, max 32)", name)
	}
	return nil
}

// Start creates (or resets) a session.
func (m *SessionManager) Start(name string) (SessionInfo, error) {
	if err := validSessionName(name); err != nil {
		return SessionInfo{}, err
	}
	if !m.Env.Installed() {
		return SessionInfo{}, fmt.Errorf("local Linux not installed (Store → Local Linux)")
	}
	m.lock().Lock()
	defer m.lock().Unlock()
	if err := os.MkdirAll(m.Env.sessionDir(), 0o700); err != nil {
		return SessionInfo{}, err
	}
	state := filepath.Join(m.Env.Root(), "root", ".cognos-session-"+name+".sh")
	_ = state
	if err := os.WriteFile(m.Env.sessionStatePath(name), []byte("# cognos session state (vars + cwd)\n"), 0o600); err != nil {
		return SessionInfo{}, err
	}
	_ = os.WriteFile(m.Env.sessionLogPath(name), nil, 0o600)
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	_ = os.WriteFile(m.Env.sessionMetaPath(name), []byte(now+"\n"+now), 0o600)
	return m.infoLocked(name)
}

// Exec runs cmd in the session: source state → cd → cmd → save state
// (exported vars + pwd) → append capped log. Returns new output.
func (m *SessionManager) Exec(ctx context.Context, name, cmd string, timeout time.Duration) (string, SessionInfo, error) {
	if err := validSessionName(name); err != nil {
		return "", SessionInfo{}, err
	}
	if strings.TrimSpace(cmd) == "" {
		return "", SessionInfo{}, fmt.Errorf("cmd required")
	}
	if len(cmd) > 64*1024 {
		return "", SessionInfo{}, fmt.Errorf("cmd too long (max 64 KiB)")
	}
	timeout = clampTimeout(timeout)
	m.lock().Lock()
	defer m.lock().Unlock()
	statePath := m.Env.sessionStatePath(name)
	if _, err := os.Stat(statePath); err != nil {
		return "", SessionInfo{}, fmt.Errorf("session %q not started", name)
	}
	// State lives on the HOST under data/linux/sessions but must be visible
	// INSIDE the rootfs: mirror it to <root>/root/.cognos-session-<name>.sh
	// (in jail mode the host path is unreachable from the rootfs cwd, so the
	// mirror inside the root is the single source the shell reads).
	mirror := filepath.Join(m.Env.Root(), "root", ".cognos-session-"+name+".sh")
	if b, err := os.ReadFile(statePath); err == nil {
		// Corruption guard (v4.1 sweep): state files are shell fragments.
		// If the file was truncated/garbled (binary bytes, nulls, or a
		// line that is neither comment/blank/export/declare/cd), refuse to
		// source it — reset to a clean header instead of executing junk.
		if !sessionStateSafe(string(b)) {
			b = []byte("# cognos session state (reset: previous state failed safety check)\n")
		}
		_ = os.MkdirAll(filepath.Dir(mirror), 0o755)
		_ = writeFileAtomic(mirror, b, 0o600)
	}
	// cwd persistence: the state file's last line is pwd output, but
	// guest absolute paths like /root/... are only meaningful inside
	// the rootfs. The wrapper cd's back before running the command;
	// an unsafe/escaping cwd is dropped (start dir /root).
	cwdPrefix := ""
	if b, err := os.ReadFile(m.Env.sessionCwdPath(name)); err == nil {
		if cwd := strings.TrimSpace(string(b)); cwd != "" && sessionCwdSafe(cwd) {
			cwdPrefix = "cd " + shellQuoteValue(cwd) + " 2>/dev/null; "
		}
	}
	statePathGuest := "/root/.cognos-session-" + name + ".sh"
	wrapped := ". " + shellQuoteValue(statePathGuest) + " 2>/dev/null; " + cwdPrefix + cmd +
		"; __rc=$?; { export -p 2>/dev/null || export; pwd; } > " + shellQuoteValue(statePathGuest+".tmp") + " 2>/dev/null; mv " + shellQuoteValue(statePathGuest+".tmp") + " " + shellQuoteValue(statePathGuest) + " 2>/dev/null; exit $__rc"
	out, err := m.Env.Exec(ctx, wrapped, timeout)
	// Copy mirrored state back to the host-side state file (atomic).
	if b, rerr := os.ReadFile(mirror); rerr == nil {
		_ = writeFileAtomic(statePath, b, 0o600)
		saveSessionCwd(m.Env.sessionCwdPath(name), b)
	}
	// Append capped scrollback (last 128 KB kept).
	logPath := m.Env.sessionLogPath(name)
	entry := "\n$ " + cmd + "\n" + out
	if b, rerr := os.ReadFile(logPath); rerr == nil {
		combined := string(b) + entry
		if len(combined) > 128*1024 {
			combined = combined[len(combined)-128*1024:]
		}
		_ = os.WriteFile(logPath, []byte(combined), 0o600)
	} else {
		_ = os.WriteFile(logPath, []byte(entry), 0o600)
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	if b, rerr := os.ReadFile(m.Env.sessionMetaPath(name)); rerr == nil {
		lines := strings.Split(string(b), "\n")
		if len(lines) >= 1 {
			_ = os.WriteFile(m.Env.sessionMetaPath(name), []byte(lines[0]+"\n"+now), 0o600)
		}
	}
	info, _ := m.infoLocked(name)
	return out, info, err
}

// Read returns the scrollback tail.
func (m *SessionManager) Read(name string, tailBytes int) (string, error) {
	if err := validSessionName(name); err != nil {
		return "", err
	}
	if tailBytes <= 0 {
		tailBytes = 16 * 1024
	}
	if tailBytes > 128*1024 {
		tailBytes = 128 * 1024
	}
	b, err := os.ReadFile(m.Env.sessionLogPath(name))
	if err != nil {
		return "", fmt.Errorf("session %q has no output yet", name)
	}
	s := string(b)
	if len(s) > tailBytes {
		s = s[len(s)-tailBytes:]
	}
	return s, nil
}

// Kill removes the session (state/log/meta). Background jobs started from
// the session are NOT signalled (labelled honestly in API/UI).
func (m *SessionManager) Kill(name string) error {
	if err := validSessionName(name); err != nil {
		return err
	}
	m.lock().Lock()
	defer m.lock().Unlock()
	_ = os.Remove(m.Env.sessionStatePath(name))
	_ = os.Remove(m.Env.sessionLogPath(name))
	_ = os.Remove(m.Env.sessionMetaPath(name))
	_ = os.Remove(m.Env.sessionCwdPath(name))
	_ = os.Remove(filepath.Join(m.Env.Root(), "root", ".cognos-session-"+name+".sh"))
	_ = os.Remove(filepath.Join(m.Env.Root(), "root", ".cognos-session-"+name+".sh.tmp"))
	return nil
}

// List returns session infos sorted by name.
func (m *SessionManager) List() []SessionInfo {
	m.lock().Lock()
	defer m.lock().Unlock()
	ents, err := os.ReadDir(m.Env.sessionDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".state.sh") {
			names = append(names, strings.TrimSuffix(e.Name(), ".state.sh"))
		}
	}
	sort.Strings(names)
	var out []SessionInfo
	for _, n := range names {
		if info, err := m.infoLocked(n); err == nil {
			out = append(out, info)
		}
	}
	return out
}

func (m *SessionManager) infoLocked(name string) (SessionInfo, error) {
	created, last := "", ""
	if b, err := os.ReadFile(m.Env.sessionMetaPath(name)); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 0 {
			created = lines[0]
		}
		if len(lines) > 1 {
			last = lines[1]
		}
	}
	scroll := 0
	if st, err := os.Stat(m.Env.sessionLogPath(name)); err == nil {
		if st.Size() > 1<<31 {
			scroll = int(^uint(0) >> 1)
		} else {
			scroll = int(st.Size())
		}
	}
	return SessionInfo{Name: name, CreatedAt: created, LastUsed: last, Scrollback: scroll, Mode: m.Env.Mode()}, nil
}

// shellQuoteValue single-quotes a value for safe interpolation into a
// guest shell command (paths are validated separately, quoting is
// defense in depth).
func shellQuoteValue(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// writeFileAtomic writes via a temp file in the same dir + rename, so a
// crash mid-write never leaves a torn state file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// sessionCwdSafe reports whether a persisted cwd is a plain absolute
// guest path with no shell metachars.
func sessionCwdSafe(cwd string) bool {
	if cwd == "" || !strings.HasPrefix(cwd, "/") || strings.ContainsAny(cwd, "\n\r\x00;|&`$<>'\"\\") {
		return false
	}
	return true
}

// saveSessionCwd extracts the trailing pwd line from saved state and
// persists it (validated) for the next Exec's cd.
func saveSessionCwd(cwdPath string, state []byte) {
	lines := strings.Split(strings.TrimRight(string(state), "\n"), "\n")
	if len(lines) == 0 {
		return
	}
	cwd := strings.TrimSpace(lines[len(lines)-1])
	if !sessionCwdSafe(cwd) {
		return
	}
	_ = writeFileAtomic(cwdPath, []byte(cwd+"\n"), 0o600)
}
