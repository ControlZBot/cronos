package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// seedMeasuredEpisode inserts an assistant episode with a trace carrying
// the given tokens_per_sec (0/malformed/heuristic variants via raw).
func seedMeasuredEpisode(t *testing.T, db *DB, sessID int64, provider, model string, tokOut int, traceJSON string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := db.sql.Exec(`INSERT INTO episodes(session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, sessID, "assistant", "reply", provider, model, 1000, 10, tokOut, "[]", traceJSON, "[]", now)
	if err != nil {
		t.Fatal(err)
	}
}

func traceWithTokS(tokS float64, heuristic bool) string {
	m := map[string]any{"tokens_per_sec": tokS, "heuristic_mode": heuristic}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestMeasuredTokSMediansAndExclusions(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sess, err := db.CreateSession("m", "auto_hybrid")
	if err != nil {
		t.Fatal(err)
	}
	// Model A (local): 5, 9, 20 tok/s → median 9, min 5, max 20.
	for _, v := range []float64{5, 9, 20} {
		seedMeasuredEpisode(t, db, sess.ID, "llamacpp", "qwen2.5-3b-q4", 100, traceWithTokS(v, false))
	}
	// Model B (cloud): 40, 60 → median 50.
	for _, v := range []float64{40, 60} {
		seedMeasuredEpisode(t, db, sess.ID, "openai", "gpt-4o-mini", 50, traceWithTokS(v, false))
	}
	// Exclusions: zero tokens_out, zero tok/s, heuristic, malformed trace.
	seedMeasuredEpisode(t, db, sess.ID, "llamacpp", "qwen2.5-3b-q4", 0, traceWithTokS(99, false))
	seedMeasuredEpisode(t, db, sess.ID, "llamacpp", "qwen2.5-3b-q4", 10, traceWithTokS(0, false))
	seedMeasuredEpisode(t, db, sess.ID, "llamacpp", "qwen2.5-3b-q4", 10, traceWithTokS(99, true))
	seedMeasuredEpisode(t, db, sess.ID, "llamacpp", "qwen2.5-3b-q4", 10, "{not json")
	// User-role rows never count.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = db.sql.Exec(`INSERT INTO episodes(session_id,role,content,provider,model,tokens_out,context_trace_json,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		sess.ID, "user", "hi", "llamacpp", "qwen2.5-3b-q4", 10, traceWithTokS(99, false), now)

	got, err := db.MeasuredTokS(500)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("groups=%d want 2: %+v", len(got), got)
	}
	byModel := map[string]MeasuredModel{}
	for _, g := range got {
		byModel[g.Model] = g
		if g.Kind != "measured" || g.LastMeasuredAt == "" {
			t.Fatalf("kind/last missing: %+v", g)
		}
	}
	a := byModel["qwen2.5-3b-q4"]
	if a.Samples != 3 || a.TokSMedian != 9 || a.TokSMin != 5 || a.TokSMax != 20 {
		t.Fatalf("A=%+v want samples=3 median=9 min=5 max=20", a)
	}
	b := byModel["gpt-4o-mini"]
	if b.Samples != 2 || b.TokSMedian != 50 || b.TokSMin != 40 || b.TokSMax != 60 {
		t.Fatalf("B=%+v want samples=2 median=50 min=40 max=60", b)
	}
	// Sorted most-samples first.
	if got[0].Model != "qwen2.5-3b-q4" {
		t.Fatalf("order=%+v want A first", got)
	}
}

func TestMeasuredTokSEmptyDB(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.MeasuredTokS(0)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty: %v (nil=%v)", got, got == nil)
	}
}
