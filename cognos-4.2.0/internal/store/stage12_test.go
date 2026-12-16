package store

import (
	"path/filepath"
	"testing"
)

func openStage12DB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestRouteIntentMemoryVsKnowledge(t *testing.T) {
	if got := RouteIntent("What did I say last time about the visa project?"); got != RouteMemory {
		t.Fatalf("personal history must route memory, got %q", got)
	}
	if got := RouteIntent("What is the TLS specification according to the docs?"); got != RouteKnowledge {
		t.Fatalf("reference question must route knowledge, got %q", got)
	}
	if got := RouteIntent("What did we discuss earlier and how does that API work according to the documentation?"); got != RouteBoth {
		t.Fatalf("mixed question must route both, got %q", got)
	}
}

func TestAmbiguousRecallComparableSources(t *testing.T) {
	clear := []Hit{
		{EpisodeID: 1, Source: "memory:A", RRFScore: 0.90},
		{EpisodeID: 2, Source: "memory:B", RRFScore: 0.10},
	}
	if AmbiguousRecall(clear) {
		t.Fatal("runaway single winner must not be ambiguous (one exact match may be used, source named)")
	}
	close := []Hit{
		{EpisodeID: 1, Source: "memory:A", RRFScore: 0.50},
		{DocumentID: 7, Source: "knowledge:Spec", RRFScore: 0.45},
	}
	if !AmbiguousRecall(close) {
		t.Fatal("comparable multi-source hits must be ambiguous (chips/questionnaire)")
	}
	single := []Hit{{EpisodeID: 1, Source: "memory:A", RRFScore: 0.5}}
	if AmbiguousRecall(single) {
		t.Fatal("single hit is never ambiguous")
	}
}

func TestCredentialVaultRoundTripAndNoPlaintextInRow(t *testing.T) {
	db := openStage12DB(t)
	if err := db.PutCredential("github:me", "api_key", "GitHub key", "secret-token-123", ""); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.GetCredential("github:me", "api_key")
	if err != nil || !ok || got != "secret-token-123" {
		t.Fatalf("vault round-trip failed: ok=%v err=%v", ok, err)
	}
	// Ciphertext must not contain the plaintext.
	var ct string
	if err := db.sql.QueryRow(`SELECT cipher_b64 FROM credentials WHERE scope='github:me'`).Scan(&ct); err != nil {
		t.Fatal(err)
	}
	if ct == "" || ct == "secret-token-123" {
		t.Fatal("credential row must hold ciphertext, not plaintext")
	}
	// Meta listing exposes no secret material.
	meta, err := db.ListCredentialMeta()
	if err != nil || len(meta) != 1 {
		t.Fatalf("meta listing: %v %+v", err, meta)
	}
	// Delete by scope.
	if err := db.DeleteCredentialsByScopePrefix("github:me"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.GetCredential("github:me", "api_key"); ok {
		t.Fatal("deleted credential must not be retrievable")
	}
}

func TestPendingDecisionLifecycle(t *testing.T) {
	db := openStage12DB(t)
	id, err := db.CreatePendingDecision("questionnaire", "github:write", "Approve?", `{}`, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := db.ListPendingDecisions("pending", 10)
	if err != nil || len(pending) != 1 || pending[0].ID != id {
		t.Fatalf("pending list: %v %+v", err, pending)
	}
	if err := db.AnswerPendingDecision(id, "answered", `{"answers":{"q1":"a"}}`); err != nil {
		t.Fatal(err)
	}
	// Double-answer must fail (decision already resolved).
	if err := db.AnswerPendingDecision(id, "answered", `{}`); err == nil {
		t.Fatal("resolving an already-resolved decision must error")
	}
	row, ok, err := db.GetPendingDecision(id)
	if err != nil || !ok || row.Status != "answered" {
		t.Fatalf("resolved row: ok=%v err=%v %+v", ok, err, row)
	}
}
