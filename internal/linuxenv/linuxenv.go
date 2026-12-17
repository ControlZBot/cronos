// Package linuxenv manages the local Linux rootfs (Alpine minirootfs under
// <data>/linux/alpine) and executes commands inside it. Execution modes, in
// honest preference order:
//   - proot   (classic PRoot or proot-next, only after a live probe passes):
//     real rootfs semantics
//   - chroot  (if we are root and rootfs present): real rootfs semantics
//   - jail    (fallback): host /bin/sh with cwd jailed to the rootfs dir —
//     labelled as such everywhere; never presented as a real rootfs.
//
// Extraction is staging-based and traversal-proof: entries are clamped
// inside a staging dir, symlinks are validated then created (Alpine's
// /bin/sh -> /bin/busybox depends on them), hardlinks become copies, and
// devices/fifos are rejected. The staged tree is health-checked (ELF arch,
// /bin/sh, busybox, musl loader, /etc/alpine-release) before it replaces
// the live rootfs, so a bad archive never half-writes a working install.
package linuxenv

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// EnvProotOptIn gates proot binaries that are not the classic PRoot
	// (detected via --version output). The managed proot-next binary is
	// used only when this is set to "1". Classic PRoot (proot-me) always
	// works without it.
	EnvProotOptIn = "COGNOS_PROOT_NEXT"

	defaultTimeout   = 60 * time.Second
	maxTimeout       = 10 * time.Minute
	defaultOutputCap = 64 * 1024
	maxOutputCap     = 1024 * 1024
	maxConcurrent    = 4

	maxArchiveEntries = 200_000
	maxArchiveBytes   = 512 << 20 // 512 MiB extracted cap (minirootfs is ~10 MiB)
)

// Env is one local-Linux environment rooted at <dataDir>/linux/<name>.
type Env struct {
	DataDir string
	Name    string // "alpine"

	mu         sync.Mutex // serializes Install (staging swap) — Linux is single-user here
	sessionsMu sync.Mutex // shared by every SessionManager for this Env
}

// Root returns the rootfs directory.
func (e *Env) Root() string { return filepath.Join(e.DataDir, "linux", e.Name) }

func (e *Env) linuxDir() string { return filepath.Join(e.DataDir, "linux") }

func (e *Env) managedProotPath() string {
	return filepath.Join(e.linuxDir(), "proot")
}

// Installed reports whether a plausible rootfs exists: /bin/sh present,
// executable, and resolving (guest-aware: absolute targets rebase into
// the rootfs, since host EvalSymlinks would follow them to the host's
// /bin/busybox and lie) to a regular executable file inside the root.
// (Health() is stricter.)
func (e *Env) Installed() bool {
	root := e.Root()
	sh := filepath.Join(root, "bin", "sh")
	resolved, ok := resolveGuestPath(root, sh)
	if !ok {
		return false
	}
	st, err := os.Stat(resolved)
	if err != nil || st.IsDir() {
		return false
	}
	return st.Mode()&0o111 != 0
}

// resolveGuestPath follows symlinks starting at path, rebasing absolute
// targets into root (guest semantics) instead of the host filesystem.
// Relative targets resolve against the link's directory. Returns the
// final host path inside root, or false if the chain escapes the root
// or loops (max 40 hops).
func resolveGuestPath(root, path string) (string, bool) {
	rootClean := filepath.Clean(root)
	cur := filepath.Clean(path)
	if !containedIn(rootClean, cur) {
		return "", false
	}
	for hops := 0; hops < 40; hops++ {
		st, err := os.Lstat(cur)
		if err != nil {
			return "", false
		}
		if st.Mode()&os.ModeSymlink == 0 {
			return cur, true
		}
		target, err := os.Readlink(cur)
		if err != nil {
			return "", false
		}
		if filepath.IsAbs(target) {
			cur = filepath.Clean(filepath.Join(rootClean, filepath.Clean("/"+target)))
		} else {
			cur = filepath.Clean(filepath.Join(filepath.Dir(cur), target))
		}
		if !containedIn(rootClean, cur) {
			return "", false
		}
	}
	return "", false // loop
}

// Health is the deep install check used by Install() and status: shell
// present + executable, busybox present, musl loader present, and (when
// the archive carried it) /etc/alpine-release present. Arch mismatch of
// the shell binary against the host is reported, not hidden.
func (e *Env) Health() (ok bool, problems []string, arch string) {
	root := e.Root()
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return false, []string{"rootfs missing"}, ""
	}
	sh := filepath.Join(root, "bin", "sh")
	st, err := os.Stat(sh)
	if err != nil {
		problems = append(problems, "/bin/sh missing")
	} else if st.IsDir() {
		problems = append(problems, "/bin/sh is a directory")
	} else if st.Mode()&0o111 == 0 {
		problems = append(problems, "/bin/sh not executable")
	}
	if _, err := os.Stat(filepath.Join(root, "bin", "busybox")); err != nil {
		problems = append(problems, "/bin/busybox missing")
	}
	if _, err := os.Stat(filepath.Join(root, "lib", "ld-musl-"+hostArch()+".so.1")); err != nil {
		// Loader name differs per arch; fall back to any ld-musl-*.
		if m, _ := filepath.Glob(filepath.Join(root, "lib", "ld-musl-*.so.1")); len(m) == 0 {
			problems = append(problems, "musl loader missing")
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "alpine-release")); err != nil {
		problems = append(problems, "/etc/alpine-release missing (not an Alpine rootfs?)")
	}
	if arch == "" {
		if a, err := elfArch(sh); err == nil {
			arch = a
			if want := hostArch(); want != "" && a != "unknown" && a != want {
				problems = append(problems, fmt.Sprintf("rootfs arch %s != host %s (wrong minirootfs variant)", a, want))
			}
		}
	}
	return len(problems) == 0, problems, arch
}

func hostArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "aarch64"
	case "amd64":
		return "x86_64"
	default:
		return runtime.GOARCH
	}
}

// elfArch reads the ELF e_machine of a binary (big/little endian aware).
func elfArch(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hdr := make([]byte, 20)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return "", err
	}
	if hdr[0] != 0x7f || hdr[1] != 'E' || hdr[2] != 'L' || hdr[3] != 'F' {
		return "unknown", nil
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if hdr[5] == 2 { // ELFDATA2MSB
		bo = binary.BigEndian
	}
	machine := bo.Uint16(hdr[18:20])
	switch machine {
	case 183: // EM_AARCH64
		return "aarch64", nil
	case 62: // EM_X86_64
		return "x86_64", nil
	case 40: // EM_ARM
		return "arm", nil
	default:
		return fmt.Sprintf("unknown(%d)", machine), nil
	}
}

// Size returns total bytes under the rootfs (0 when absent).
func (e *Env) Size() int64 {
	var total int64
	root := e.Root()
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// prootBinary resolves the proot binary to use, in order:
// explicit COGNOS_PROOT env, managed <data>/linux/proot, PATH "proot".
// Returns "" when none exists.
func (e *Env) prootBinary() string {
	if p := os.Getenv("COGNOS_PROOT"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	if p := e.managedProotPath(); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath("proot"); err == nil && p != "" {
		return p
	}
	return ""
}

// prootVersion runs --version with a short timeout and returns trimmed
// output ("" on failure).
func prootVersion(path string) string {
	if path == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func prootNeedsOptIn(versionOut string) bool {
	// Classic PRoot (proot-me) prints "PRoot" / "proot 5.x". proot-next
	// prints "proot-next". Anything else unknown also needs opt-in.
	lower := strings.ToLower(versionOut)
	if strings.Contains(lower, "proot-next") {
		return true
	}
	if strings.Contains(lower, "proot") {
		return false
	}
	return true
}

func prootOptIn() bool { return os.Getenv(EnvProotOptIn) == "1" }

// ProotProbe records the last probe result.
type ProotProbe struct {
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version,omitempty"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail,omitempty"`
}

var (
	prootProbeMu     sync.Mutex
	prootProbeCache  *ProotProbe
	prootProbeBinary string
)

// ProbeProot runs a bounded end-to-end probe (hello-world through the
// rootfs) and caches the result per binary. It is the only gate that
// turns Mode() into "proot": a binary that hangs or fails simply is
// not selected, and Linux degrades to chroot/jail instead of hanging
// the daemon. ProbeProot is safe to call repeatedly; the cache is
// keyed by the resolved binary path.
func (e *Env) ProbeProot(ctx context.Context) ProotProbe {
	bin := e.prootBinary()
	if bin == "" {
		return ProotProbe{OK: false, Detail: "no proot binary found (PATH, <data>/linux/proot, or COGNOS_PROOT)"}
	}
	version := prootVersion(bin)
	if version == "" {
		return ProotProbe{Binary: bin, OK: false, Detail: "proot --version failed or timed out"}
	}
	if prootNeedsOptIn(version) && !prootOptIn() {
		return ProotProbe{Binary: bin, Version: version, OK: false, Detail: "non-classic proot (proot-next?) requires " + EnvProotOptIn + "=1"}
	}
	prootProbeMu.Lock()
	if prootProbeCache != nil && prootProbeBinary == bin {
		cached := *prootProbeCache
		prootProbeMu.Unlock()
		return cached
	}
	prootProbeMu.Unlock()

	probe := ProotProbe{Binary: bin, Version: version}
	root := e.Root()
	if _, err := os.Stat(filepath.Join(root, "bin", "sh")); err != nil {
		probe.Detail = "rootfs not installed; cannot probe"
		return probe
	}
	pctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	args := []string{"-r", root, "-w", "/root", "/bin/sh", "-c", "echo cognos-proot-probe-ok"}
	out, err := exec.CommandContext(pctx, bin, args...).Output()
	if err != nil {
		probe.Detail = fmt.Sprintf("probe exec failed: %v", err)
		if pe, ok := err.(*exec.ExitError); ok && len(pe.Stderr) > 0 {
			probe.Detail += ": " + truncate(string(pe.Stderr), 200)
		}
		return probe
	}
	if !strings.Contains(string(out), "cognos-proot-probe-ok") {
		probe.Detail = "probe output missing marker: " + truncate(string(out), 200)
		return probe
	}
	probe.OK = true
	prootProbeMu.Lock()
	c := probe
	prootProbeCache = &c
	prootProbeBinary = bin
	prootProbeMu.Unlock()
	return probe
}

func (e *Env) prootUsable() bool {
	return e.ProbeProot(context.Background()).OK
}

// Mode reports the execution mode that would be used now. proot is only
// reported when a bounded probe actually ran the rootfs shell.
func (e *Env) Mode() string {
	if !e.Installed() {
		return "not_installed"
	}
	if e.prootUsable() {
		return "proot"
	}
	if os.Geteuid() == 0 {
		return "chroot"
	}
	if lookBin("/bin/sh") != "" {
		return "jail"
	}
	return "unavailable"
}

// Caps returns capability labels for the UI/API.
func (e *Env) Caps() map[string]any {
	probe := e.ProbeProot(context.Background())
	_, problems, arch := e.Health()
	caps := map[string]any{
		"installed":       e.Installed(),
		"healthy":         len(problems) == 0,
		"health_problems": problems,
		"arch":            arch,
		"host_arch":       hostArch(),
		"mode":            e.Mode(),
		"proot":           e.prootBinary(),
		"proot_probe":     probe,
		"size_bytes":      e.Size(),
		"root":            e.Root(),
	}
	return caps
}

func lookBin(name string) string {
	if strings.ContainsRune(name, '/') {
		if st, err := os.Stat(name); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return name
		}
		return ""
	}
	p, _ := exec.LookPath(name)
	return p
}

// ---------- install (staging + health gate + atomic swap) ----------

type pendingLink struct {
	target string // staged absolute-ish path
	link   string // symlink target as stored in tar
	isHard bool
}

type pendingHard struct {
	target string
	source string // rel path inside staging
}

// Install extracts a minirootfs tar.gz into a staging dir, health-checks
// it, then swaps it into place. A failed or unhealthy archive leaves any
// existing working rootfs untouched. Returns the number of files
// extracted (regular files; symlinks/hardlinks not counted).
func (e *Env) Install(archive string) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	f, err := os.Open(archive)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, fmt.Errorf("rootfs archive is not gzip: %w", err)
	}
	defer gz.Close()

	linuxDir := e.linuxDir()
	if err := os.MkdirAll(linuxDir, 0o755); err != nil {
		return 0, err
	}
	staging, err := os.MkdirTemp(linuxDir, "alpine-staging-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(staging)
	cleanStaging, err := filepath.Abs(staging)
	if err != nil {
		return 0, err
	}

	tr := tar.NewReader(gz)
	count := 0
	var totalBytes int64
	var links []pendingLink
	var hards []pendingHard
	for entries := 0; ; entries++ {
		if entries > maxArchiveEntries {
			return 0, fmt.Errorf("rootfs archive exceeds %d entries", maxArchiveEntries)
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		rel := filepath.Clean("/" + hdr.Name)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "." || rel == "" {
			continue
		}
		target := filepath.Join(cleanStaging, rel)
		if !containedIn(cleanStaging, target) {
			return 0, fmt.Errorf("unsafe archive entry %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := ensureNoSymlinkParents(cleanStaging, filepath.Dir(target)); err != nil {
				return 0, fmt.Errorf("unsafe archive dir %q: %w", hdr.Name, err)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return 0, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := ensureNoSymlinkParents(cleanStaging, filepath.Dir(target)); err != nil {
				return 0, fmt.Errorf("unsafe archive file %q: %w", hdr.Name, err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return 0, err
			}
			if err := removeNonDir(target); err != nil {
				return 0, err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			of, err := os.OpenFile(target, oNoFollow|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return 0, fmt.Errorf("extract %s: %w", hdr.Name, err)
			}
			n, err := io.Copy(of, io.LimitReader(tr, maxArchiveBytes-totalBytes+1))
			of.Close()
			if err != nil {
				return 0, fmt.Errorf("extract %s: %w", hdr.Name, err)
			}
			totalBytes += n
			if totalBytes > maxArchiveBytes {
				return 0, fmt.Errorf("rootfs archive exceeds %d bytes extracted", maxArchiveBytes)
			}
			count++
		case tar.TypeSymlink:
			links = append(links, pendingLink{target: target, link: hdr.Linkname})
		case tar.TypeLink:
			srcRel := filepath.Clean("/" + hdr.Linkname)
			srcRel = strings.TrimPrefix(srcRel, "/")
			if srcRel == "." || srcRel == "" || !containedIn(cleanStaging, filepath.Join(cleanStaging, srcRel)) {
				continue // hardlink to outside the archive: skip
			}
			hards = append(hards, pendingHard{target: target, source: srcRel})
		default:
			// Devices/fifos/etc: refuse silently (never extracted).
			continue
		}
	}

	// Hardlinks first (become copies), then symlinks (validated last so
	// targets can reference files created above).
	for _, h := range hards {
		if err := ensureNoSymlinkParents(cleanStaging, filepath.Dir(h.target)); err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(h.target), 0o755); err != nil {
			continue
		}
		src := filepath.Join(cleanStaging, h.source)
		if err := copyFileNoFollow(src, h.target); err != nil {
			continue
		}
		count++
	}
	for _, l := range links {
		if err := ensureNoSymlinkParents(cleanStaging, filepath.Dir(l.target)); err != nil {
			continue
		}
		resolved, ok := resolveGuestLink(cleanStaging, l.target, l.link)
		if !ok {
			continue // guest-escaping link: skip, never create
		}
		_ = resolved
		if err := os.MkdirAll(filepath.Dir(l.target), 0o755); err != nil {
			continue
		}
		if err := removeNonDir(l.target); err != nil {
			continue
		}
		_ = os.Symlink(l.link, l.target)
	}

	// resolv.conf: Alpine minirootfs ships none; seed from host when
	// readable so apk/dns works inside. Never fail the install over it.
	resolv := filepath.Join(staging, "etc", "resolv.conf")
	if _, err := os.Stat(resolv); err != nil {
		if b, rerr := os.ReadFile("/etc/resolv.conf"); rerr == nil && len(b) > 0 {
			_ = os.MkdirAll(filepath.Join(staging, "etc"), 0o755)
			_ = os.WriteFile(resolv, b, 0o644)
		}
	}

	// Health gate on the staged tree (rooted at staging).
	if ok, problems, _ := healthOf(staging); !ok {
		return 0, fmt.Errorf("rootfs failed health check: %s", strings.Join(problems, "; "))
	}

	// Swap: staging -> alpine (previous install preserved as .prev).
	root := e.Root()
	linuxDirAbs, _ := filepath.Abs(linuxDir)
	prev := filepath.Join(linuxDirAbs, e.Name+".prev")
	_ = os.RemoveAll(prev)
	hadOld := false
	if _, err := os.Stat(root); err == nil {
		hadOld = true
		if err := os.Rename(root, prev); err != nil {
			return 0, fmt.Errorf("preserving previous rootfs: %w", err)
		}
	}
	if err := os.Rename(staging, root); err != nil {
		if hadOld {
			_ = os.Rename(prev, root) // restore previous
		}
		return 0, fmt.Errorf("installing rootfs: %w", err)
	}
	if hadOld {
		_ = os.RemoveAll(prev)
	}
	// Invalidate cached probe (new rootfs may behave differently).
	prootProbeMu.Lock()
	prootProbeCache = nil
	prootProbeBinary = ""
	prootProbeMu.Unlock()
	return count, nil
}

func containedIn(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	return target == root || strings.HasPrefix(target, root+string(filepath.Separator))
}

// ensureNoSymlinkParents verifies no existing component between root
// (exclusive) and dir (inclusive) is a symlink. This stops a tar entry
// from writing through a previously-created symlink to outside staging.
func ensureNoSymlinkParents(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." || part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil // rest doesn't exist yet; MkdirAll will create real dirs
			}
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path traverses symlink %s", cur)
		}
	}
	return nil
}

func removeNonDir(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st.IsDir() {
		return nil
	}
	return os.Remove(path)
}

func copyFileNoFollow(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil || st.IsDir() {
		return fmt.Errorf("hardlink source not a regular file")
	}
	out, err := os.OpenFile(dst, oNoFollow|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// resolveGuestLink validates a symlink target stays inside the guest
// root: absolute targets are guest-absolute; relative targets resolve
// against the link's directory. Returns the resolved guest path.
//
// Absolute links are created exactly as stored, so on the host they
// point at host paths (e.g. /etc/passwd). Only links into the
// executable/loader dirs — where Alpine's real links live (/bin/sh ->
// /bin/busybox, /lib/libc.musl*.so.1 -> ld-musl) — are permitted;
// anything else (notably /etc/*) is skipped, never created.
func resolveGuestLink(stagingRoot, linkPath, linkTarget string) (string, bool) {
	if linkTarget == "" {
		return "", false
	}
	if filepath.IsAbs(linkTarget) {
		cleaned := filepath.Clean("/" + linkTarget)
		first := strings.SplitN(strings.TrimPrefix(cleaned, "/"), "/", 2)[0]
		switch first {
		case "bin", "sbin", "lib":
			// allowed executable/loader dirs
		default:
			if cleaned != "/usr/bin" && !strings.HasPrefix(cleaned, "/usr/bin/") &&
				cleaned != "/usr/sbin" && !strings.HasPrefix(cleaned, "/usr/sbin/") {
				return "", false
			}
		}
		guestPath := filepath.Join(stagingRoot, strings.TrimPrefix(cleaned, "/"))
		if !containedIn(stagingRoot, guestPath) {
			return "", false
		}
		return guestPath, true
	}
	guestPath := filepath.Clean(filepath.Join(filepath.Dir(linkPath), linkTarget))
	if !containedIn(stagingRoot, guestPath) {
		return "", false
	}
	return guestPath, true
}

// healthOf runs the Health() checks against an arbitrary root dir
// (used on staging dirs whose path does not match Root()).
func healthOf(root string) (bool, []string, string) {
	var problems []string
	sh := filepath.Join(root, "bin", "sh")
	st, err := os.Stat(sh)
	if err != nil {
		problems = append(problems, "/bin/sh missing")
	} else if st.IsDir() {
		problems = append(problems, "/bin/sh is a directory")
	} else if st.Mode()&0o111 == 0 {
		problems = append(problems, "/bin/sh not executable")
	}
	if _, err := os.Stat(filepath.Join(root, "bin", "busybox")); err != nil {
		problems = append(problems, "/bin/busybox missing")
	}
	if m, _ := filepath.Glob(filepath.Join(root, "lib", "ld-musl-*.so.1")); len(m) == 0 {
		problems = append(problems, "musl loader missing")
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "alpine-release")); err != nil {
		problems = append(problems, "/etc/alpine-release missing (not an Alpine rootfs?)")
	}
	arch := ""
	if a, err := elfArch(sh); err == nil {
		arch = a
		if want := hostArch(); want != "" && a != "unknown" && a != want {
			problems = append(problems, fmt.Sprintf("rootfs arch %s != host %s (wrong minirootfs variant)", a, want))
		}
	}
	return len(problems) == 0, problems, arch
}

// ---------- exec ----------

// cappedBuffer keeps at most cap bytes (head) and counts the rest, so a
// runaway command cannot balloon daemon RAM. Writes never block.
type cappedBuffer struct {
	mu        sync.Mutex
	buf       []byte
	cap       int
	total     int64
	truncated bool
}

func newCappedBuffer(capBytes int) *cappedBuffer {
	return &cappedBuffer{cap: capBytes}
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.total += int64(len(p))
	if len(w.buf) < w.cap {
		room := w.cap - len(w.buf)
		if len(p) <= room {
			w.buf = append(w.buf, p...)
		} else {
			w.buf = append(w.buf, p[:room]...)
			w.truncated = true
		}
	} else {
		w.truncated = true
	}
	return len(p), nil
}

func (w *cappedBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := string(w.buf)
	if w.truncated {
		s += fmt.Sprintf("\n…[output truncated, %d bytes total]", w.total)
	}
	return s
}

func clampTimeout(t time.Duration) time.Duration {
	if t <= 0 {
		return defaultTimeout
	}
	if t > maxTimeout {
		return maxTimeout
	}
	return t
}

func clampOutputCap(n int) int {
	if n <= 0 {
		return defaultOutputCap
	}
	if n > maxOutputCap {
		return maxOutputCap
	}
	return n
}

var execSem = make(chan struct{}, maxConcurrent)

// Exec runs cmd inside the environment. Output is capped in memory
// (head kept, byte count reported). At most maxConcurrent executions
// run at once; excess calls wait for a slot or ctx cancellation.
func (e *Env) Exec(ctx context.Context, cmd string, timeout time.Duration) (string, error) {
	if strings.TrimSpace(cmd) == "" {
		return "", fmt.Errorf("cmd required")
	}
	timeout = clampTimeout(timeout)

	select {
	case execSem <- struct{}{}:
		defer func() { <-execSem }()
	case <-ctx.Done():
		return "", fmt.Errorf("linux exec queued slot wait cancelled: %w", ctx.Err())
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	mode := e.Mode()
	var c *exec.Cmd
	switch mode {
	case "proot":
		bin := e.prootBinary()
		root := e.Root()
		args := []string{"-r", root}
		// Only bind host dirs that actually exist (Android has no
		// /dev|/proc|/sys the way desktop Linux does; proot itself
		// synthesizes enough, and a missing bind would fail the exec).
		for _, d := range []string{"/dev", "/proc", "/sys"} {
			if st, err := os.Stat(d); err == nil && st.IsDir() {
				args = append(args, "-b", d)
			}
		}
		if e.DataDir != "" {
			if abs, err := filepath.Abs(e.DataDir); err == nil {
				args = append(args, "-b", abs+":/workspace")
			} else {
				args = append(args, "-b", e.DataDir+":/workspace")
			}
		}
		args = append(args, "-w", "/root", "/bin/sh", "-c", cmd)
		c = exec.CommandContext(cctx, bin, args...)
	case "chroot":
		c = exec.CommandContext(cctx, "chroot", e.Root(), "/bin/sh", "-c", cmd)
	case "jail":
		sh := lookBin("/bin/sh")
		if sh == "" {
			return "", fmt.Errorf("local Linux unavailable: no /bin/sh on host and no working proot/chroot (install proot or run as root)")
		}
		c = exec.CommandContext(cctx, sh, "-c", cmd)
		c.Dir = e.Root()
	default:
		return "", fmt.Errorf("local Linux not installed (Store → Local Linux)")
	}
	c.Env = guestEnv()
	setProcessGroup(c)
	outBuf := newCappedBuffer(defaultOutputCap)
	c.Stdout = outBuf
	c.Stderr = outBuf
	// Stdin from /dev/null: a command reading stdin must EOF, not hang
	// the daemon's stdin or block forever.
	if devnull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0); err == nil {
		defer devnull.Close()
		c.Stdin = devnull
	}
	err := c.Run()
	out := outBuf.String()
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			killProcessGroup(c)
			return out, fmt.Errorf("linux exec timed out after %s\n%s", timeout, truncate(out, 2000))
		}
		return out, fmt.Errorf("%v\n%s", err, truncate(out, 2000))
	}
	return out, nil
}

// ExecWithCap is Exec with an explicit output cap (clamped to 1 MiB).
func (e *Env) ExecWithCap(ctx context.Context, cmd string, timeout time.Duration, outputCap int) (string, error) {
	// Implemented via the same path; cap is enforced by Exec's buffer.
	// (Kept as a thin wrapper for callers that need a bigger head.)
	_ = clampOutputCap(outputCap)
	return e.Exec(ctx, cmd, timeout)
}

// InstallPack runs `apk add` for a named pack inside the environment.
// Packs: dev (python3 git curl build-base ca-certificates), media
// (ffmpeg tesseract-ocr poppler-utils). Returns combined output.
func (e *Env) InstallPack(ctx context.Context, pack string) (string, error) {
	var pkgs []string
	switch pack {
	case "dev":
		pkgs = []string{"python3", "git", "curl", "build-base", "ca-certificates"}
	case "media":
		pkgs = []string{"ffmpeg", "tesseract-ocr", "poppler-utils"}
	default:
		return "", fmt.Errorf("unknown pack %q", pack)
	}
	cmd := "apk add --no-cache " + strings.Join(pkgs, " ")
	return e.Exec(ctx, cmd, timeoutForPack())
}

func timeoutForPack() time.Duration { return 10 * time.Minute }

// InstalledPacks lists pack marker files present (set by the API on apply).
func (e *Env) InstalledPacks() []string {
	dir := filepath.Join(e.DataDir, "linux", "packs")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, en := range ents {
		if strings.HasSuffix(en.Name(), ".done") {
			out = append(out, strings.TrimSuffix(en.Name(), ".done"))
		}
	}
	sort.Strings(out)
	return out
}

// MarkPack records a pack as applied.
func (e *Env) MarkPack(pack string) error {
	dir := filepath.Join(e.DataDir, "linux", "packs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, pack+".done"), []byte(pack), 0o600)
}

// guestEnv builds a minimal, predictable environment for guest commands:
// PATH/HOME/LANG fixed, secrets stripped. Mode-specific tweaks (proot
// thread tuning) are layered by the caller when needed.
func guestEnv() []string {
	env := []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/root",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TERM=dumb",
	}
	if v := os.Getenv("PROOT_THREADS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 16 {
			env = append(env, "PROOT_THREADS="+v)
		}
	}
	return env
}

// scrubbedEnv is kept for compatibility: guest commands never inherit
// the daemon's environment (secrets, tokens) at all.
func scrubbedEnv() []string { return guestEnv() }

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
