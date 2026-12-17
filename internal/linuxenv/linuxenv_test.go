package linuxenv

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func writeTar(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range entries {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}
		if name == "bin/sh" || name == "bin/busybox" {
			hdr.Mode = 0o755
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	// Symlink escaping the guest root (must be skipped, never created).
	_ = tw.WriteHeader(&tar.Header{Name: "bin/evil-link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = gz.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeHealthTar builds a minimal-but-healthy Alpine-shaped archive:
// busybox + /bin/sh symlink -> busybox + musl loader + alpine-release.
// This mirrors the real minirootfs layout that Install must accept.
func writeHealthTar(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name string, mode int64, content []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	write("bin/busybox", 0o755, []byte("fake busybox"))
	if err := tw.WriteHeader(&tar.Header{Name: "bin/sh", Typeflag: tar.TypeSymlink, Linkname: "/bin/busybox"}); err != nil {
		t.Fatal(err)
	}
	write("lib/ld-musl-aarch64.so.1", 0o755, []byte("fake loader"))
	write("etc/alpine-release", 0o644, []byte("3.20.3\n"))
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = gz.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallClampsTraversal(t *testing.T) {
	data := t.TempDir()
	archive := filepath.Join(data, "mini.tar.gz")
	writeTar(t, archive, map[string][]byte{
		"bin/sh":                   []byte("fake busybox placeholder"),
		"bin/busybox":              []byte("fake busybox"),
		"lib/ld-musl-aarch64.so.1": []byte("fake loader"),
		"etc/alpine-release":       []byte("3.20.3\n"),
		"etc/motd":                 []byte("hello\n"),
		"../../evil.txt":           []byte("pwned"),
		"/abs-escape.txt":          []byte("pwned2"),
		"a/../../evil2.txt":        []byte("pwned3"),
	})
	env := &Env{DataDir: data, Name: "alpine"}
	n, err := env.Install(archive)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if n < 2 {
		t.Fatalf("expected >=2 files extracted, got %d", n)
	}
	if !env.Installed() {
		t.Fatal("bin/sh should exist after install")
	}
	// Nothing escaped the root.
	for _, esc := range []string{
		filepath.Join(data, "evil.txt"),
		filepath.Join(data, "evil2.txt"),
		filepath.Join(filepath.Dir(data), "evil.txt"),
		"/abs-escape.txt",
	} {
		if _, err := os.Stat(esc); err == nil {
			t.Fatalf("traversal escaped to %s", esc)
		}
	}
	// Guest-escaping symlink was skipped, not created.
	if _, err := os.Lstat(filepath.Join(env.Root(), "bin", "evil-link")); err == nil {
		t.Fatal("guest-escaping symlink must be skipped")
	}
	// Legit content present.
	b, err := os.ReadFile(filepath.Join(env.Root(), "etc", "motd"))
	if err != nil || string(b) != "hello\n" {
		t.Fatalf("motd wrong: %v %q", err, b)
	}
}

func TestInstallPreservesBusyboxSymlink(t *testing.T) {
	data := t.TempDir()
	archive := filepath.Join(data, "mini.tar.gz")
	writeHealthTar(t, archive)
	env := &Env{DataDir: data, Name: "alpine"}
	if _, err := env.Install(archive); err != nil {
		t.Fatalf("install healthy archive: %v", err)
	}
	if !env.Installed() {
		t.Fatal("/bin/sh must resolve after install (busybox symlink)")
	}
	// Read guest-aware: a host read of bin/sh follows /bin/busybox to the
	// host's busybox, which is exactly the trap Installed() avoids.
	resolved, ok := resolveGuestPath(env.Root(), filepath.Join(env.Root(), "bin", "sh"))
	if !ok {
		t.Fatal("bin/sh must resolve inside the rootfs (guest-aware)")
	}
	b, err := os.ReadFile(resolved)
	if err != nil || string(b) != "fake busybox" {
		t.Fatalf("/bin/sh should read busybox content, got %v %q", err, b)
	}
	ok, problems, _ := env.Health()
	if !ok {
		t.Fatalf("installed rootfs must be healthy, problems: %v", problems)
	}
}

func TestInstallRejectsUnhealthyArchive(t *testing.T) {
	data := t.TempDir()
	archive := filepath.Join(data, "mini.tar.gz")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "etc/motd", Mode: 0o644, Size: 3})
	_, _ = tw.Write([]byte("hi\n"))
	_ = tw.Close()
	_ = gz.Close()
	if err := os.WriteFile(archive, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{DataDir: data, Name: "alpine"}
	if _, err := env.Install(archive); err == nil {
		t.Fatal("unhealthy archive (no shell) must be rejected")
	}
	if env.Installed() {
		t.Fatal("rejected archive must not install a rootfs")
	}
}

func TestModeWhenAbsent(t *testing.T) {
	env := &Env{DataDir: t.TempDir(), Name: "alpine"}
	if env.Mode() != "not_installed" {
		t.Fatalf("mode = %s", env.Mode())
	}
	if env.Installed() {
		t.Fatal("should not be installed")
	}
}

func TestCappedBufferBoundsMemory(t *testing.T) {
	buf := newCappedBuffer(10)
	big := make([]byte, 1<<20)
	for i := range big {
		big[i] = 'x'
	}
	if _, err := buf.Write(big); err != nil {
		t.Fatal(err)
	}
	if len(buf.buf) > 10 {
		t.Fatalf("buffer exceeded cap: %d", len(buf.buf))
	}
	if !buf.truncated || buf.total != int64(len(big)) {
		t.Fatalf("truncated=%v total=%d", buf.truncated, buf.total)
	}
}

func TestGuestEnvStripsSecrets(t *testing.T) {
	t.Setenv("COGNOS_TOKEN", "super-secret")
	t.Setenv("OPENAI_API_KEY", "sk-test")
	env := guestEnv()
	for _, kv := range env {
		if kv == "COGNOS_TOKEN=super-secret" || kv == "OPENAI_API_KEY=sk-test" {
			t.Fatalf("secret leaked into guest env: %s", kv)
		}
	}
	hasPath := false
	for _, kv := range env {
		if kv == "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" {
			hasPath = true
		}
	}
	if !hasPath {
		t.Fatal("guest PATH missing")
	}
}

func TestHealthOfMissingRootfs(t *testing.T) {
	ok, problems, _ := healthOf(filepath.Join(t.TempDir(), "nope"))
	if ok {
		t.Fatal("missing rootfs cannot be healthy")
	}
	if len(problems) == 0 {
		t.Fatal("problems must explain the failure")
	}
}
