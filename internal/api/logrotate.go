package api

import (
	"os"
	"path/filepath"
	"sync"
)

// rotatingLogWriter caps a supervised process log at maxBytes (default 10 MB),
// rotating to <path>.1 (single generation). Writes never block the child on
// rotation errors — the fallback is to keep writing to the current file.
type rotatingLogWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	f        *os.File
	size     int64
}

func newRotatingLogWriter(path string, maxBytes int64) (*rotatingLogWriter, error) {
	if maxBytes <= 0 {
		maxBytes = 10 << 20
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	return &rotatingLogWriter{path: path, maxBytes: maxBytes, f: f, size: size}, nil
}

func (w *rotatingLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size+int64(len(p)) > w.maxBytes {
		w.rotateLocked()
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingLogWriter) rotateLocked() {
	if w.f != nil {
		_ = w.f.Close()
	}
	_ = os.Rename(w.path, w.path+".1")
	// Truncate-create fresh (also drops any leftover >1 gen).
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err == nil {
		w.f = f
		w.size = 0
	}
}

func (w *rotatingLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		return w.f.Close()
	}
	return nil
}

// superviseLogPath returns the log path for a process name (kept in one place
// so startProcess and rotation agree).
func superviseLogPath(dataDir, name string) string {
	return filepath.Join(dataDir, "logs", sanitizeName(name)+".log")
}
