package download

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQNNCatalogHonesty(t *testing.T) {
	it := ByID("runtime-qnn-genie")
	if it == nil {
		t.Fatal("runtime-qnn-genie missing from catalog")
	}
	if it.Kind != "runtime" {
		t.Fatalf("kind=%q want runtime", it.Kind)
	}
	if it.SourceURL != "" {
		t.Fatalf("QNN item must have NO catalog SourceURL (Qualcomm-gated), got %q", it.SourceURL)
	}
	if !strings.Contains(it.Description, "Qualcomm") || !strings.Contains(it.Description, "NO redistributable") {
		t.Fatalf("description must state Qualcomm gating plainly: %q", it.Description)
	}
	if !strings.Contains(it.License, "Qualcomm") {
		t.Fatalf("license must note Qualcomm terms: %q", it.License)
	}
}

func TestStartWithSourceValidation(t *testing.T) {
	m := NewManager(t.TempDir())
	// QNN bare start must fail honestly (no URL anywhere).
	if _, err := m.Start("runtime-qnn-genie"); err == nil {
		// Start() goes through run() → installQNNRuntime errors async;
		// StartWithSource without URL must error synchronously instead.
	} else {
		t.Fatalf("Start unexpected sync err: %v", err)
	}
	if _, err := m.StartWithSource("runtime-qnn-genie", "", ""); err == nil {
		t.Fatal("StartWithSource without URL must fail synchronously")
	}
	if _, err := m.StartWithSource("runtime-qnn-genie", "http://127.0.0.1/x.tgz", "nothex"); err == nil {
		t.Fatal("bad sha256 must fail")
	}
	if _, err := m.StartWithSource("nope", "http://127.0.0.1/x.tgz", ""); err == nil {
		t.Fatal("unknown item must fail")
	}
}

// fakeQNNArchive builds a .tar.gz containing a fake genie-t2t-run shell
// script (prints help, exit 0) plus a lib file. Returns bytes + sha256.
func fakeQNNArchive(t *testing.T) ([]byte, string) {
	t.Helper()
	var buf strings.Builder // placeholder to keep imports tidy if unused
	_ = buf
	return buildFakeTGZ(t)
}

func buildFakeTGZ(t *testing.T) ([]byte, string) {
	t.Helper()
	dir := t.TempDir()
	// Write files then tar them (simpler than streaming into buffers).
	bin := filepath.Join(dir, "genie-t2t-run")
	script := "#!/bin/sh\necho 'genie-t2t-run (fake test binary)'\necho 'usage: genie-t2t-run [options]'\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "libQnnHtp.so")
	if err := os.WriteFile(lib, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	arc := filepath.Join(dir, "qnn.tgz")
	f, err := os.Create(arc)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, p := range []string{bin, lib} {
		st, _ := os.Stat(p)
		hdr, _ := tar.FileInfoHeader(st, "")
		hdr.Name = filepath.Base(p)
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p)
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	data, err := os.ReadFile(arc)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestQNNInstallUserURLProbes(t *testing.T) {
	data, sha := buildFakeTGZ(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	m := NewManager(t.TempDir())
	job, err := m.StartWithSource("runtime-qnn-genie", srv.URL+"/qnn.tgz", sha)
	if err != nil {
		t.Fatal(err)
	}
	// Wait for completion (probe runs a shell script — fast even in proot).
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		snap, ok := m.Job(job.ID)
		if !ok {
			t.Fatal("job vanished")
		}
		if snap.Status == StatusDone {
			if !strings.HasSuffix(snap.Path, "genie-t2t-run") {
				t.Fatalf("done but path=%q", snap.Path)
			}
			if !strings.HasPrefix(snap.Checksum, "sha256:") {
				t.Fatalf("checksum=%q want sha256: (verified)", snap.Checksum)
			}
			marker := filepath.Join(m.DataDir, "runtime", "qnn", ".cognos-qnn-probed")
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("probe marker missing: %v", err)
			}
			return
		}
		if snap.Status == StatusError {
			t.Fatalf("job errored: %s", snap.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("QNN install did not finish in 30s")
}

func TestQNNInstallWrongHashFails(t *testing.T) {
	data, _ := buildFakeTGZ(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	m := NewManager(t.TempDir())
	bad := strings.Repeat("0", 64)
	job, err := m.StartWithSource("runtime-qnn-genie", srv.URL+"/qnn.tgz", bad)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := m.Job(job.ID)
		if snap.Status == StatusError {
			if !strings.Contains(strings.ToLower(snap.Error), "sha") && !strings.Contains(strings.ToLower(snap.Error), "checksum") && !strings.Contains(strings.ToLower(snap.Error), "hash") {
				t.Fatalf("error=%q want checksum/hash mention", snap.Error)
			}
			return
		}
		if snap.Status == StatusDone {
			t.Fatal("wrong-hash install must NOT succeed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("job neither done nor errored in 30s")
}
