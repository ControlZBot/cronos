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
		if name == "bin/sh" {
			hdr.Mode = 0o755
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	// Symlink entry (must be skipped, never created).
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

func TestInstallClampsTraversal(t *testing.T) {
	data := t.TempDir()
	archive := filepath.Join(data, "mini.tar.gz")
	writeTar(t, archive, map[string][]byte{
		"bin/sh":            []byte("fake busybox placeholder"),
		"etc/motd":          []byte("hello\n"),
		"../../evil.txt":    []byte("pwned"),
		"/abs-escape.txt":   []byte("pwned2"),
		"a/../../evil2.txt": []byte("pwned3"),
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
	// Symlink was skipped, not created.
	if _, err := os.Lstat(filepath.Join(env.Root(), "bin", "evil-link")); err == nil {
		t.Fatal("symlink entry must be skipped")
	}
	// Legit content present.
	b, err := os.ReadFile(filepath.Join(env.Root(), "etc", "motd"))
	if err != nil || string(b) != "hello\n" {
		t.Fatalf("motd wrong: %v %q", err, b)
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
