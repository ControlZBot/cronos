package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func mustOpen(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.SQL().Close() })
	return db
}

// TestContradictionInvalidation: a single-valued predicate supersedes, history kept.
func TestContradictionInvalidation(t *testing.T) {
	db := mustOpen(t)
	sess, _ := db.CreateSession("s", "")
	ep := &Episode{SessionID: sess.ID, Role: "user", Content: "cognos listens on port 8080"}
	if err := db.AppendEpisode(ep); err != nil {
		t.Fatal(err)
	}
	r1, contradicted, err := db.UpsertRelation("cognos", "listens_on_port", "8080", "value", 0.6, ep.ID, "heuristic")
	if err != nil {
		t.Fatal(err)
	}
	if contradicted != 0 {
		t.Fatalf("first insert contradicted=%d, want 0", contradicted)
	}
	r2, contradicted, err := db.UpsertRelation("cognos", "listens_on_port", "9090", "value", 0.6, ep.ID, "heuristic")
	if err != nil {
		t.Fatal(err)
	}
	if contradicted != r1.ID {
		t.Fatalf("contradicted=%d want old %d", contradicted, r1.ID)
	}
	old, err := db.RelationByID(r1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.InvalidatedAt == "" {
		t.Fatal("old relation must be invalidated, not deleted")
	}
	act, err := db.ActiveRelationsFiltered("cognos", "listens_on_port", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(act) != 1 || act[0].ID != r2.ID || act[0].Object != "9090" {
		t.Fatalf("active = %+v, want single 9090", act)
	}
	// Exact duplicate reinforces instead of duplicating.
	r3, _, err := db.UpsertRelation("cognos", "listens_on_port", "9090", "value", 0.6, ep.ID, "heuristic")
	if err != nil {
		t.Fatal(err)
	}
	if r3.ID != r2.ID {
		t.Fatalf("duplicate created #%d, want reinforce #%d", r3.ID, r2.ID)
	}
}

// TestHybridSearchRRF: BM25 and dense lists fuse; ranks recorded.
func TestHybridSearchRRF(t *testing.T) {
	db := mustOpen(t)
	doc, _, err := db.InsertDocument("notes", "paste", "", HashText("seed"), "{}")
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{
		"the cognos daemon listens on port 8080 for local api calls",
		"cooking recipes for pasta and tomato sauce",
		"port forwarding through adb reverse for the phone",
	}
	for i, tx := range texts {
		if _, err := db.InsertChunk(doc.ID, 0, i, tx, HashEmbedding(tx)); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := db.HybridSearch("cognos port", SearchParams{Limit: 3, QueryVec: HashEmbedding("cognos port")})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("expected hits")
	}
	if hits[0].ChunkID == 0 {
		t.Fatal("chunk id missing")
	}
	found := false
	for _, h := range hits {
		if h.Text == texts[0] {
			found = true
		}
		if h.RRFScore <= 0 {
			t.Fatalf("rrf score must be positive: %+v", h)
		}
	}
	if !found {
		t.Fatalf("top fused results missing the cognos chunk: %+v", hits)
	}
}

// TestSalienceDecayAndPin: decay shrinks effective salience; pinned exempt.
func TestSalienceDecayAndPin(t *testing.T) {
	db := mustOpen(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	db.now = func() time.Time { return base }
	r, _, err := db.UpsertRelation("svc", "version_is", "1.0", "value", 0.7, 0, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetRelationPinned(r.ID, true); err != nil {
		t.Fatal(err)
	}
	db.now = func() time.Time { return base.Add(200 * 24 * time.Hour) }
	rel, err := db.RelationByID(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Effective != rel.Salience {
		t.Fatalf("pinned must not decay: eff=%v base=%v", rel.Effective, rel.Salience)
	}
	if err := db.SetRelationPinned(r.ID, false); err != nil {
		t.Fatal(err)
	}
	rel, _ = db.RelationByID(r.ID)
	if rel.Effective >= rel.Salience*0.5 {
		t.Fatalf("unpinned should decay below 50%% after 200d: eff=%v base=%v", rel.Effective, rel.Salience)
	}
}

// TestCartridgeSearchRO: a read-only pack searches via BM25 without writes.
func TestCartridgeSearchRO(t *testing.T) {
	db := mustOpen(t)
	path := filepath.Join(t.TempDir(), "pack.db")
	cdb, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE chunks(id INTEGER PRIMARY KEY, text TEXT)`,
		`CREATE VIRTUAL TABLE chunks_fts USING fts5(text, content='chunks', content_rowid='id')`,
		`INSERT INTO chunks(id,text) VALUES(1,'thermal throttling thresholds for snapdragon')`,
		`INSERT INTO chunks(id,text) VALUES(2,'unrelated cooking notes')`,
		`INSERT INTO chunks_fts(rowid,text) VALUES(1,'thermal throttling thresholds for snapdragon')`,
		`INSERT INTO chunks_fts(rowid,text) VALUES(2,'unrelated cooking notes')`,
	}
	for _, s := range stmts {
		if _, err := cdb.Exec(s); err != nil {
			t.Fatalf("cartridge setup %q: %v", s[:30], err)
		}
	}
	cdb.Close()

	hits, err := db.SearchCartridge(path, "thermal throttling", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("cartridge hits empty")
	}
	if hits[0].BM25Rank != 1 {
		t.Fatalf("rank=%d want 1", hits[0].BM25Rank)
	}
}

// HashText is a tiny test-local content hash (mirrors ingest.Hash).
func HashText(s string) string { return fmt.Sprintf("h-%d-%s", len(s), s) }

// BenchmarkHybridSearch10k records dense+BM25 fusion latency at 10k chunks.
func BenchmarkHybridSearch10k(b *testing.B) {
	dir := b.TempDir()
	db, err := Open(filepath.Join(dir, "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.SQL().Close()
	doc, _, _ := db.InsertDocument("bench", "paste", "", "bench-hash", "{}")
	words := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"}
	for i := 0; i < 10000; i++ {
		tx := fmt.Sprintf("chunk %d %s %s %s embedded benchmark text", i, words[i%8], words[(i+3)%8], words[(i+5)%8])
		if _, err := db.InsertChunk(doc.ID, 0, i%100, tx, HashEmbedding(tx)); err != nil {
			b.Fatal(err)
		}
	}
	q := "alpha delta embedded"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := db.HybridSearch(q, SearchParams{Limit: 8, QueryVec: HashEmbedding(q)})
		if err != nil {
			b.Fatal(err)
		}
		if len(hits) == 0 {
			b.Fatal("no hits")
		}
	}
}
