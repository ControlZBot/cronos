// Watched folders: poll-based directory watching (no fsnotify dependency —
// proot-friendly). New/changed text files are ingested; the content hash in
// the documents table dedupes unchanged files across sweeps.
package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cognos/internal/store"
)

// WatchConfig describes one watched folder.
type WatchConfig struct {
	Path     string `json:"path"`
	Interval string `json:"interval,omitempty"` // Go duration, default 60s
	Enabled  bool   `json:"enabled"`
}

func (w WatchConfig) interval() time.Duration {
	if w.Interval == "" {
		return time.Minute
	}
	d, err := time.ParseDuration(w.Interval)
	if err != nil || d < 5*time.Second {
		return time.Minute
	}
	return d
}

// WatchState is the persisted last-sweep state (path → sha256+size).
type WatchState struct {
	Files map[string]string `json:"files"`
}

// ScanFolder walks dir (depth ≤ 3, ≤ 500 files) and returns files whose
// content hash differs from the recorded state.
func ScanFolder(dir string, prev map[string]string) (changed []string, next map[string]string, err error) {
	next = map[string]string{}
	count := 0
	walkErr := filepath.WalkDir(dir, func(path string, de os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if de.IsDir() {
			// Depth guard: stop descending past 3 levels.
			rel, _ := filepath.Rel(dir, path)
			if strings.Count(rel, string(os.PathSeparator)) >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if count >= 500 {
			return filepath.SkipAll
		}
		if !ingestableExt(path) {
			return nil
		}
		sum, err := hashFile(path)
		if err != nil {
			return nil
		}
		count++
		next[path] = sum
		if prev[path] != sum {
			changed = append(changed, path)
		}
		return nil
	})
	return changed, next, walkErr
}

func ingestableExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".json", ".log", ".rst":
		return true
	}
	return false
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, 25<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

const maxWatchFileBytes = 5 << 20

// IngestFolder ingests all changed files in dir (used on demand; the watcher
// loop calls ScanFolder itself). Returns count of files ingested.
func IngestFolder(ctx context.Context, db *store.DB, dir string, embed func(string) (store.Embedding, error)) (int, error) {
	changed, _, err := ScanFolder(dir, map[string]string{})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range changed {
		select {
		case <-ctx.Done():
			return n, ctx.Err()
		default:
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) > maxWatchFileBytes {
			continue
		}
		if _, err := IngestTextWithEmbedder(db, filepath.Base(p), "watch:"+dir, string(b), embed); err == nil {
			n++
		}
	}
	return n, nil
}
