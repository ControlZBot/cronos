// Package linuxenv manages the local Linux rootfs (Alpine minirootfs under
// <data>/linux/alpine) and executes commands inside it. Execution modes, in
// honest preference order:
//   - proot   (if a proot binary exists): real rootfs semantics
//   - chroot  (if we are root and rootfs present): real rootfs semantics
//   - jail    (fallback): host /bin/sh with cwd jailed to the rootfs dir —
//     labelled as such everywhere; never presented as a real rootfs.
//
// Extraction is traversal-proof: absolute paths and `..` are clamped inside
// the root, symlinks/hardlinks/devices are rejected (a minirootfs needs only
// regular files + dirs + a few safe symlinks like /etc/resolv.conf → which we
// recreate as regular files after install).
package linuxenv

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Env is one local-Linux environment rooted at <dataDir>/linux/<name>.
type Env struct {
	DataDir string
	Name    string // "alpine"
}

// Root returns the rootfs directory.
func (e *Env) Root() string { return filepath.Join(e.DataDir, "linux", e.Name) }

// Installed reports whether a plausible rootfs exists (has /bin/sh file).
func (e *Env) Installed() bool {
	st, err := os.Stat(filepath.Join(e.Root(), "bin", "sh"))
	return err == nil && !st.IsDir()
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

// Mode reports the execution mode that would be used now.
func (e *Env) Mode() string {
	if !e.Installed() {
		return "not_installed"
	}
	if p, err := exec.LookPath("proot"); err == nil && p != "" {
		return "proot"
	}
	if os.Geteuid() == 0 {
		return "chroot"
	}
	return "jail"
}

// Caps returns capability labels for the UI/API.
func (e *Env) Caps() map[string]any {
	return map[string]any{
		"installed":  e.Installed(),
		"mode":       e.Mode(),
		"proot":      lookBin("proot"),
		"size_bytes": e.Size(),
		"root":       e.Root(),
	}
}

func lookBin(name string) string {
	p, _ := exec.LookPath(name)
	return p
}

// Install extracts a minirootfs tar.gz into the root (traversal-safe).
// Returns the number of files extracted.
func (e *Env) Install(archive string) (int, error) {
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

	root := e.Root()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return 0, err
	}
	cleanRoot := filepath.Clean(root)
	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return count, err
		}
		// Clamp target inside root (strip leading /, resolve ..).
		rel := filepath.Clean("/" + hdr.Name)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "." || rel == "" {
			continue
		}
		target := filepath.Join(cleanRoot, rel)
		if !strings.HasPrefix(filepath.Clean(target), cleanRoot) {
			return count, fmt.Errorf("unsafe archive entry %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return count, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return count, err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			of, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return count, err
			}
			if _, err := io.Copy(of, tr); err != nil {
				of.Close()
				return count, fmt.Errorf("extract %s: %w", hdr.Name, err)
			}
			of.Close()
			count++
		case tar.TypeSymlink, tar.TypeLink:
			// Skip links entirely (minirootfs works without them for our
			// purposes; busybox sh is a real file in Alpine minirootfs).
			// Log-free skip keeps the install honest and safe.
			continue
		default:
			// Devices/fifos/etc: skip.
			continue
		}
	}
	// Ensure resolv.conf exists so apk/dns works inside (regular file copy
	// of the host's, when readable).
	if _, err := os.Stat(filepath.Join(root, "etc", "resolv.conf")); err != nil {
		if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
			_ = os.MkdirAll(filepath.Join(root, "etc"), 0o755)
			_ = os.WriteFile(filepath.Join(root, "etc", "resolv.conf"), b, 0o644)
		}
	}
	return count, nil
}

// Exec runs cmd inside the environment. Output is capped at 64 KB.
func (e *Env) Exec(ctx context.Context, cmd string, timeout time.Duration) (string, error) {
	if cmd == "" {
		return "", fmt.Errorf("cmd required")
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > 300*time.Second {
		timeout = 300 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	mode := e.Mode()
	var c *exec.Cmd
	switch mode {
	case "proot":
		// v4 shared workspace: bind the cognos data dir at /workspace inside
		// the rootfs so agent files and Linux files are the same bytes.
		wsArgs := []string{"-R", e.Root(), "-b", "/dev", "-b", "/proc", "-b", "/sys"}
		if e.DataDir != "" {
			wsArgs = append(wsArgs, "-b", e.DataDir+":/workspace")
		}
		wsArgs = append(wsArgs, "-w", "/root", "/bin/sh", "-c", cmd)
		c = exec.CommandContext(cctx, lookBin("proot"), wsArgs...)
	case "chroot":
		c = exec.CommandContext(cctx, "chroot", e.Root(), "/bin/sh", "-c", cmd)
	case "jail":
		c = exec.CommandContext(cctx, "/bin/sh", "-c", cmd)
		c.Dir = e.Root()
	default:
		return "", fmt.Errorf("local Linux not installed (Store → Local Linux)")
	}
	c.Env = scrubbedEnv()
	var buf bytes.Buffer
	c.Stdout = &buf
	c.Stderr = &buf
	err := c.Run()
	out := buf.String()
	if len(out) > 64*1024 {
		out = out[:64*1024] + fmt.Sprintf("\n…[truncated %d bytes]", len(out)-64*1024)
	}
	if err != nil {
		return out, fmt.Errorf("%v\n%s", err, truncate(out, 2000))
	}
	return out, nil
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
	return e.Exec(ctx, cmd, 10*time.Minute)
}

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

func scrubbedEnv() []string {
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

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
