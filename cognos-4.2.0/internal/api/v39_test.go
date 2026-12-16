package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"cognos/internal/infer"
	"cognos/internal/memory"
	"cognos/internal/store"
)

// TestSignalDiminishingReturns39 (v3.9 Stage 4): feedback saturates
// logarithmically — 50 verdicts must NOT lock a package permanently
// beyond the ±30 cap, and 1 verdict must still move the score.
func TestSignalDiminishingReturns39(t *testing.T) {
	now := time.Now()
	in := signalInput{Kind: "device_notification", Pkg: "com.x", At: now}
	plain := scoreSignal(in, nil, now, false)
	one := &signalRule{Key: "pkg:com.x", Important: 1}
	three := &signalRule{Key: "pkg:com.x", Important: 3}
	fifty := &signalRule{Key: "pkg:com.x", Important: 50}
	s1 := scoreSignal(in, one, now, false)
	s3 := scoreSignal(in, three, now, false)
	s50 := scoreSignal(in, fifty, now, false)
	if !(s1.Score > plain.Score) {
		t.Fatalf("1 verdict must raise score: plain=%d one=%d", plain.Score, s1.Score)
	}
	if !(s3.Score > s1.Score) {
		t.Fatalf("3 verdicts must exceed 1: s1=%d s3=%d", s1.Score, s3.Score)
	}
	// Asymptotic: 50 verdicts within the ±30 cap over the plain score.
	if s50.Score-plain.Score > 30 {
		t.Fatalf("50 verdicts gain %d > cap 30 (linear regression?)", s50.Score-plain.Score)
	}
	// Diminishing: marginal gain 10→50 is smaller than gain 0→10.
	ten := scoreSignal(in, &signalRule{Key: "pkg:com.x", Important: 10}, now, false)
	if (s50.Score - ten.Score) >= (ten.Score - plain.Score) {
		t.Fatalf("gains must diminish: 0->10=%d 10->50=%d", ten.Score-plain.Score, s50.Score-ten.Score)
	}
}

// TestSignalRecencyContinuous39: recency is monotonic across ages.
func TestSignalRecencyContinuous39(t *testing.T) {
	now := time.Now()
	sco := func(age time.Duration) int {
		return scoreSignal(signalInput{Kind: "device_notification", Pkg: "com.y", At: now.Add(-age)}, nil, now, false).Score
	}
	a5m, a1h, a6h, a23h := sco(5*time.Minute), sco(time.Hour), sco(6*time.Hour), sco(23*time.Hour)
	if !(a5m > a1h && a1h > a6h && a6h > a23h) {
		t.Fatalf("recency must be monotonic: 5m=%d 1h=%d 6h=%d 23h=%d", a5m, a1h, a6h, a23h)
	}
	old := sco(48 * time.Hour)
	if old >= a23h {
		t.Fatalf("≥24h must score below 23h (older penalty): old=%d 23h=%d", old, a23h)
	}
}

// TestBandPrecision39: readout math over seeded rules.
func TestBandPrecision39(t *testing.T) {
	rules := map[string]signalRule{
		"pkg:a": {Key: "pkg:a", Important: 3, Unimportant: 1},
		"pkg:b": {Key: "pkg:b", Important: 0, Unimportant: 2},
	}
	out := bandPrecision(rules)
	if out["important"] != 3 || out["unimportant"] != 3 {
		t.Fatalf("verdict totals wrong: %v", out)
	}
	if p, _ := out["precision"].(float64); p != 0.5 {
		t.Fatalf("precision=%v want 0.5", out["precision"])
	}
	if !strings.Contains(out["note"].(string), "65/40") {
		t.Fatalf("note must state bands unchanged: %v", out)
	}
}

// --- Stage 1: embedder threading / tag filtering / decay / budget ---

func fakeEmbed(text string) (store.Embedding, error) {
	return store.HashEmbedding("FAKE::" + text), nil
}

func fakeVec(text string) []float32 {
	v, _ := fakeEmbed(text)
	return v
}

func seedTaggedChunk(t *testing.T, db *store.DB, text, tag string) int64 {
	t.Helper()
	doc, _, err := db.InsertDocument("t39-"+tag, "paste", "", fmt.Sprintf("h-%s-%d", tag, time.Now().UnixNano()), "{}")
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.InsertChunkTagged(doc.ID, 0, 0, text, fakeVec(text), tag)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTagFiltering39(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	_ = ts
	db := srv.DB
	seedTaggedChunk(t, db, "alpha bravo charlie", "model-a")
	seedTaggedChunk(t, db, "alpha bravo charlie two", "model-b")
	hits, err := db.HybridSearch("alpha bravo", store.SearchParams{Limit: 8, QueryVec: fakeVec("alpha bravo"), ActiveTag: "model-a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.EmbeddingTag != "" && h.EmbeddingTag != "model-a" {
			t.Fatalf("mixed-tag hit leaked: %+v", h)
		}
	}
	// searchDebug reports mode + tag honestly.
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/search/debug?q=alpha", nil)
	if code != 200 {
		t.Fatalf("searchDebug: %d %v", code, b)
	}
	if b["embedder_mode"] == nil || b["active_tag"] == nil {
		t.Fatalf("searchDebug missing v3.9 fields: %v", b)
	}
	// Auth gate.
	code2, _ := doReq(t, "GET", ts.URL+"/api/v1/search/debug?q=alpha", "", nil)
	if code2 != 401 {
		t.Fatalf("searchDebug no-token code=%d want 401", code2)
	}
}

func TestEmbedderThreading39(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	seedTaggedChunk(t, db, "threading probe chunk one", "model-a")
	hits, mode, err := db.SearchHybridWithEmbedder("threading probe", 5, 60, fakeEmbed, "model-a")
	if err != nil || mode != "real" || len(hits) == 0 {
		t.Fatalf("real embedder: mode=%q hits=%d err=%v", mode, len(hits), err)
	}
	_, mode2, _ := db.SearchHybridWithEmbedder("threading probe", 5, 60, nil, "")
	if mode2 != "hash_fallback" {
		t.Fatalf("nil embedder must fall back honestly, got %q", mode2)
	}
	// Pack records embedder mode in trace.
	_, _, trace, _ := memory.Pack(db, memory.PackInput{
		Query: "threading probe", BudgetTokens: 2000,
		Embedder: fakeEmbed, ActiveTag: "model-a",
	})
	if trace.EmbedderMode != "real" {
		t.Fatalf("pack trace embedder_mode=%q want real", trace.EmbedderMode)
	}
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/search/debug?q=threading", nil)
	if code != 200 || b["embedder_mode"] != "hash_fallback" {
		t.Fatalf("no provider configured ⇒ hash_fallback expected: %d %v", code, b["embedder_mode"])
	}
}

func TestDecayIdempotentProvenance39(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	sess, _ := db.CreateSession("d39", "")
	ep := &store.Episode{SessionID: sess.ID, Role: "user", Content: "x"}
	_ = db.AppendEpisode(ep)
	committed, _, err := db.UpsertRelation("cognos", "listens_on_port", "8080", "value", 0.7, ep.ID, "llm")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-400 * 24 * time.Hour).Format("2006-01-02T15:04:05Z")
	_ = db.SQL()
	db.SQL().Exec(`UPDATE relations SET created_at=?, updated_at=? WHERE id=?`, old, old, committed.ID)
	prop, _, _ := db.UpsertRelation("scratch", "note", "temp", "concept", 0.3, ep.ID, "heuristic")
	db.SQL().Exec(`UPDATE relations SET created_at=?, updated_at=? WHERE id=?`, old, old, prop.ID)
	n1, err := db.DecayPass()
	if err != nil {
		t.Fatal(err)
	}
	if n1 < 1 {
		t.Fatalf("first pass must decay the committed old fact, got %d", n1)
	}
	n2, _ := db.DecayPass()
	if n2 != 0 {
		t.Fatalf("second pass must be idempotent (0 new), got %d", n2)
	}
	// Pinned exempt.
	pinned, _, _ := db.UpsertRelation("cognos", "version_is", "3.9", "value", 0.9, ep.ID, "llm")
	db.SQL().Exec(`UPDATE relations SET created_at=?, updated_at=?, pinned=1 WHERE id=?`, old, old, pinned.ID)
	n3, _ := db.DecayPass()
	_ = n3
	var pc int
	db.SQL().QueryRow(`SELECT COUNT(*) FROM memory_events WHERE relation_id=? AND event_type='decayed'`, pinned.ID).Scan(&pc)
	if pc != 0 {
		t.Fatalf("pinned fact must never decay-log, got %d events", pc)
	}
}

func TestBudgetCapThermal39(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	if _, err := db.UpsertProvider(store.Provider{
		Name: "tiny39", Kind: "local", BaseURL: "http://127.0.0.1:9", Enabled: true,
		Priority: 1, ContextTokens: 1024, Roles: []string{"chat"},
	}); err != nil {
		t.Fatal(err)
	}
	srv.Router = &infer.Router{DB: db}
	b, notes := srv.Router.EffectiveBudget(4096)
	if b > 1024 {
		t.Fatalf("budget %d must cap at provider context 1024 (notes=%v)", b, notes)
	}
	hot := &infer.Router{DB: db, HasThermal: true, ThermalMaxC: 90}
	if !hot.HeavyRestricted() {
		t.Fatal(">85°C must restrict heavy role")
	}
	if got := hot.ProvidersFor(infer.RoleHeavy); len(got) != 0 {
		t.Fatalf("heavy providers must be empty when restricted, got %d", len(got))
	}
	_, hnotes := hot.BudgetMultiplier()
	if !strings.Contains(strings.Join(hnotes, " "), "heavy role restricted") {
		t.Fatalf(">85 note must promise restriction: %v", hnotes)
	}
}

// --- Stage 5: weekly template, knowledge updates, cascade-lite ---

func TestWeeklyTemplate39(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	code, b := doJSON(t, ts, tok, "POST", "/api/v1/templates", map[string]any{"id": "weekly_review"})
	if code != 200 || b["ok"] != true {
		t.Fatalf("create weekly: %d %v", code, b)
	}
	code, b = doJSON(t, ts, tok, "POST", "/api/v1/templates", map[string]any{"id": "weekly_review"})
	if code != 200 || b["already"] != true {
		t.Fatalf("second POST must be idempotent already=true: %d %v", code, b)
	}
	jobs, _ := srv.DB.ListJobs()
	found := false
	for _, j := range jobs {
		if j.Action == "weekly_review" {
			found = true
		}
	}
	if !found {
		t.Fatalf("weekly_review job not created: %+v", jobs)
	}
	if !strings.Contains(srv.weeklyReviewText(), "Nudges") {
		t.Fatal("weekly review text must carry nudge stats line")
	}
}

func TestKnowledgeUpdates39(t *testing.T) {
	ts, srv, tok := newStoreTestServer(t)
	db := srv.DB
	sess, _ := db.CreateSession("ku39", "")
	ep := &store.Episode{SessionID: sess.ID, Role: "user", Content: "Ali moved"}
	_ = db.AppendEpisode(ep)
	if _, _, err := db.UpsertRelation("Ali", "located_at", "Dubai", "person", 0.7, ep.ID, "llm"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.UpsertRelation("Ali", "located_at", "Berlin", "person", 0.7, ep.ID, "llm"); err != nil {
		t.Fatal(err)
	}
	ups, err := db.RecentKnowledgeUpdates(5)
	if err != nil || len(ups) == 0 || ups[0].NewObject != "Berlin" {
		t.Fatalf("updates=%+v err=%v", ups, err)
	}
	code, b := doJSON(t, ts, tok, "GET", "/api/v1/memory/context?q=Ali", nil)
	if code != 200 {
		t.Fatalf("context: %d %v", code, b)
	}
	ku, _ := b["knowledge_updates"].([]any)
	if len(ku) == 0 {
		t.Fatalf("contextBrief missing knowledge_updates: %v", b)
	}
	// Today carries the line too.
	code, tb := doJSON(t, ts, tok, "GET", "/api/v1/today", nil)
	if code != 200 {
		t.Fatalf("today: %d", code)
	}
	mem, _ := tb["memory"].(map[string]any)
	list, _ := mem["knowledge_updates"].([]any)
	if len(list) == 0 {
		t.Fatalf("today memory missing knowledge_updates: %v", mem)
	}
}

func TestCascadeLite39(t *testing.T) {
	_, srv, _ := newStoreTestServer(t)
	db := srv.DB
	sess, _ := db.CreateSession("c39", "")
	ep := &store.Episode{SessionID: sess.ID, Role: "user", Content: "cognos listens on port 9999"}
	if err := db.AppendEpisode(ep); err != nil {
		t.Fatal(err)
	}
	called := false
	svc := &memory.Service{DB: db, HeavyExtractor: func(ctx context.Context, prompt string) (string, error) {
		called = true
		return `{"facts":[{"subject":"cognos","predicate":"listens_on_port","object":"9999","kind":"value","confidence":0.9}],"decisions":[],"preferences":[],"open_tasks":[],"entities":[]}`, nil
	}}
	if _, err := svc.ConsolidateSession(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatalf("low-conf heuristic must escalate to heavy (notes=%v)", svc.CascadeNotes)
	}
	// Sentinel gate: GateFn false ⇒ heavy never consulted.
	sess2, _ := db.CreateSession("c39b", "")
	ep2 := &store.Episode{SessionID: sess2.ID, Role: "user", Content: "cognos listens on port 7777"}
	_ = db.AppendEpisode(ep2)
	called2 := false
	svc2 := &memory.Service{DB: db, GateFn: func() bool { return false }, HeavyExtractor: func(ctx context.Context, prompt string) (string, error) {
		called2 = true
		return `{"facts":[]}`, nil
	}}
	_, _ = svc2.ConsolidateSession(context.Background(), sess2.ID)
	if called2 {
		t.Fatal("cascade-lite must never run in sentinel")
	}
	// Cloud-free: absent heavy provider ⇒ heuristic stands, no error.
	sess3, _ := db.CreateSession("c39c", "")
	ep3 := &store.Episode{SessionID: sess3.ID, Role: "user", Content: "cognos listens on port 5555"}
	_ = db.AppendEpisode(ep3)
	svc3 := &memory.Service{DB: db, HeavyExtractor: func(ctx context.Context, prompt string) (string, error) {
		return "", fmt.Errorf("no heavy provider configured")
	}}
	if _, err := svc3.ConsolidateSession(context.Background(), sess3.ID); err != nil {
		t.Fatalf("absent heavy must not fail consolidation: %v", err)
	}
}

var _ = json.Marshal
var _ = context.Background
