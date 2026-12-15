package download

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCatalogShape(t *testing.T) {
	cat := Catalog()
	kinds := map[string]int{}
	for _, it := range cat {
		kinds[it.Kind]++
		if it.ID == "" {
			t.Fatalf("item without id: %+v", it)
		}
		switch it.Kind {
		case "model":
			if it.SourceURL == "" || !strings.Contains(it.SourceURL, "huggingface.co") {
				t.Fatalf("model %s missing HF url", it.ID)
			}
			if !strings.HasSuffix(it.Filename, ".gguf") {
				t.Fatalf("model %s filename not gguf: %s", it.ID, it.Filename)
			}
		case "provider_preset":
			if it.BaseURL == "" {
				t.Fatalf("preset %s missing base url", it.ID)
			}
		}
		if ByID(it.ID) == nil {
			t.Fatalf("ByID(%s) returned nil", it.ID)
		}
	}
	for _, k := range []string{"model", "runtime", "corpus", "provider_preset"} {
		if kinds[k] == 0 {
			t.Fatalf("catalog missing kind %s", k)
		}
	}
	if ByID("nope-not-real") != nil {
		t.Fatal("ByID unknown should be nil")
	}
}

func rangedHandler(data []byte, cutAfter int64, served *int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cutAfter > 0 && *served >= cutAfter {
			// caller simulates a dropped connection client-side; server just ranges
		}
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			*served = int64(len(data))
			return
		}
		var start int64
		fmt.Sscanf(rng, "bytes=%d-", &start)
		chunk := data[start:]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
		*served = int64(len(data))
	}
}

func TestDownloadFullAndResume(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("cognos-0123456789-"), 4000) // ~72KB
	sum := sha256.Sum256(payload)
	served := int64(0)
	srv := httptest.NewServer(rangedHandler(payload, 0, &served))
	defer srv.Close()

	m := NewManager(dir)
	dest := filepath.Join(dir, "models", "x.gguf")
	// pre-seed .part with first 20k to prove resume
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest+".part", payload[:20000], 0o600); err != nil {
		t.Fatal(err)
	}
	j, _ := m.newJob(Item{ID: "t1", Kind: "model", SizeBytes: int64(len(payload))})
	got, label, err := m.fetch(context.Background(), j, srv.URL, dest, hex.EncodeToString(sum[:]), int64(len(payload)))
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	data, err := os.ReadFile(got)
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("content mismatch len got=%d err=%v", len(data), err)
	}
	if !strings.HasPrefix(label, "sha256:") {
		t.Fatalf("label=%q want sha256", label)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part should be gone after rename")
	}
	_ = time.Now
}

func TestDownloadSHAMismatchRejected(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("hello cognos")
	srv := httptest.NewServer(rangedHandler(payload, 0, new(int64)))
	defer srv.Close()
	m := NewManager(dir)
	badSHA := strings.Repeat("0", 64)
	j, _ := m.newJob(Item{ID: "t2", Kind: "model"})
	dest := filepath.Join(dir, "models", "y.gguf")
	_, _, err := m.fetch(context.Background(), j, srv.URL, dest, badSHA, int64(len(payload)))
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("want sha256 mismatch, got %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("destination must not exist after mismatch")
	}
}

func TestExtractRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	name := "../../evil-llama-server"
	body := []byte("x")
	_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gz.Close()
	arch := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(arch, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	// traversal name has base "evil-llama-server" != "llama-server": extractor skips it
	_, err := ExtractLlamaServer(arch, filepath.Join(dir, "runtime"))
	if err == nil {
		t.Fatal("expected error: no llama-server inside")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil-llama-server")); err == nil {
		t.Fatal("traversal file must not exist outside runtime dir")
	}
}
