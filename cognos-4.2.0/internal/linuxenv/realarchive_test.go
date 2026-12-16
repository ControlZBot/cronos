package linuxenv

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRealAlpineArchiveE2E installs the real Alpine minirootfs (fetched
// to tmp/linux-check/alpine.tar.gz during development) when present and
// execs inside it via chroot. Skipped when the archive is absent, so CI
// stays hermetic.
func TestRealAlpineArchiveE2E(t *testing.T) {
	archive := os.Getenv("COGNOS_TEST_ALPINE_TAR")
	if archive == "" {
		t.Skip("COGNOS_TEST_ALPINE_TAR not set; skipping real-archive e2e")
	}
	if _, err := os.Stat(archive); err != nil {
		t.Skipf("archive %s absent: %v", archive, err)
	}
	data := t.TempDir()
	env := &Env{DataDir: data, Name: "alpine"}
	n, err := env.Install(archive)
	if err != nil {
		t.Fatalf("Install(real Alpine): %v", err)
	}
	if n < 50 {
		t.Fatalf("expected dozens of regular files (rest are symlinks), got %d", n)
	}
	if !env.Installed() {
		t.Fatal("Installed() must be true for real Alpine")
	}
	if ok, problems, arch := env.Health(); !ok {
		t.Fatalf("Health() problems: %v (arch=%s)", problems, arch)
	}
	// Sanity files that must survive install.
	for _, f := range []string{"bin/sh", "bin/busybox", "lib/ld-musl-aarch64.so.1", "etc/alpine-release", "etc/resolv.conf"} {
		p := filepath.Join(env.Root(), f)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s after install: %v", f, err)
		}
	}
	// Exec via chroot (root in sandbox). Proot probe is expected to fail
	// here (proot-next hangs under this sandbox's proot) — that's fine;
	// chroot must carry the exec.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := env.Exec(ctx, "echo COGNOS_E2E_OK; uname -m; id; ls -l /bin/sh", 20*time.Second)
	if err != nil {
		t.Fatalf("Exec via %s failed: %v\nout=%s", env.Mode(), err, out)
	}
	found := false
	for _, want := range []string{"COGNOS_E2E_OK"} {
		if len(out) >= len(want) {
			for i := 0; i+len(want) <= len(out); i++ {
				if out[i:i+len(want)] == want {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("expected COGNOS_E2E_OK in output, got: %q", out)
	}
	t.Logf("mode=%s out=%q", env.Mode(), out)
}
