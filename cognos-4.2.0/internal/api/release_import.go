package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// POST /api/v1/store/models/import — multipart "file" (.gguf, user's own
// model file: abliterated/fine-tuned builds included). Streams to
// <data>/models/<sha12>-<name>.gguf with SHA-256 in one pass (8 GB cap).
// InstalledModels() discovers it as file:<name>; modelLoad accepts it.
func (s *Server) modelImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	const maxImport = 8 << 30
	r.Body = http.MaxBytesReader(w, r.Body, maxImport+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "bad_upload", "expected multipart/form-data with field 'file'")
		return
	}
	var part *struct{ filename string }
	var filename string
	var filePart io.Reader
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, 400, "bad_upload", err.Error())
			return
		}
		if p.FormName() == "file" {
			filename = p.FileName()
			filePart = p
			part = &struct{ filename string }{filename: filename}
			break
		}
	}
	_ = part
	if filePart == nil || filename == "" {
		writeErr(w, 400, "missing_file", "file part required")
		return
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if ext != ".gguf" {
		writeErr(w, 415, "unsupported_type", "only .gguf model files can be imported (got "+ext+")")
		return
	}
	dir := s.DL.ModelsDir()
	tmp, err := os.CreateTemp(dir, "import-*.part")
	if err != nil {
		writeErr(w, 500, "temp_error", err.Error())
		return
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(filePart, maxImport+1))
	tmp.Close()
	if err != nil {
		_ = os.Remove(tmp.Name())
		writeErr(w, 400, "read_error", err.Error())
		return
	}
	if n > maxImport {
		_ = os.Remove(tmp.Name())
		writeErr(w, 413, "too_large", "model file exceeds 8 GB")
		return
	}
	sum := hex.EncodeToString(h.Sum(nil))
	safe := sanitizeModelName(strings.TrimSuffix(filename, filepath.Ext(filename)))
	finalName := sum[:12] + "-" + safe + ".gguf"
	final := filepath.Join(dir, finalName)
	if err := os.Rename(tmp.Name(), final); err != nil {
		_ = os.Remove(tmp.Name())
		writeErr(w, 500, "store_error", err.Error())
		return
	}
	_ = os.Chmod(final, 0o600)
	s.audit("model_import", map[string]any{"filename": finalName, "bytes": n, "sha256": sum})
	writeJSON(w, 201, map[string]any{
		"id": "file:" + finalName, "filename": finalName,
		"size": n, "sha256": sum,
		"note": "your own file — checksum is of this copy; no upstream verification claimed",
	})
}

func sanitizeModelName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, rn := range s {
		switch {
		case rn >= 'a' && rn <= 'z', rn >= 'A' && rn <= 'Z', rn >= '0' && rn <= '9', rn == '-', rn == '_', rn == '.':
			b.WriteRune(rn)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		out = "model"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}
