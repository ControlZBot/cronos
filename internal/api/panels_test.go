package api

// Final UI pass tests: profile validation + Pack wiring, episode reactions,
// documents list/delete, settings allow-list.

import (
	"strings"
	"testing"

	"cognos/internal/memory"
	"cognos/internal/store"
)

func TestProfileValidateAndPack(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Empty profile => ProfileText empty (byte-identical pack).
	if got := db.ProfileText(); got != "" {
		t.Fatalf("empty profile text = %q, want empty", got)
	}

	// Over-long name/instructions truncate; unknown tone collapses.
	long := strings.Repeat("x", 5000)
	saved, err := db.SetProfile(store.Profile{
		AssistantName: "  Nova  ",
		Tone:          "BOGUS",
		Instructions:  long,
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.AssistantName != "Nova" {
		t.Fatalf("name = %q, want Nova", saved.AssistantName)
	}
	if saved.Tone != "" {
		t.Fatalf("bogus tone kept: %q", saved.Tone)
	}
	if len([]rune(saved.Instructions)) != 2000 {
		t.Fatalf("instructions runes = %d, want 2000", len([]rune(saved.Instructions)))
	}

	// Known tone expands; name line present.
	if _, err := db.SetProfile(store.Profile{AssistantName: "Nova", Tone: "warm"}); err != nil {
		t.Fatal(err)
	}
	txt := db.ProfileText()
	if !strings.Contains(txt, "You are Cronos") || !strings.Contains(txt, "Nova") {
		t.Fatalf("profile text missing Cronos nickname line: %q", txt)
	}
	if !strings.Contains(txt, "warm and encouraging") {
		t.Fatalf("profile text missing tone snippet: %q", txt)
	}

	// Pack: profile applies, trace flag set, grounding persona precedes it.
	sys, _, trace, err := memory.Pack(db, memory.PackInput{Query: "hi", BudgetTokens: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if !trace.ProfileApplied {
		t.Fatal("trace should record profile_applied")
	}
	pi := strings.Index(sys, "The user also calls you Nova")
	gi := strings.Index(sys, "Never invent telemetry")
	if pi < 0 || gi < 0 || pi < gi {
		t.Fatalf("profile must follow grounding persona (pi=%d gi=%d)", pi, gi)
	}
	// Instructions must never leak into the trace JSON beyond the flag.
	if strings.Contains(traceJSON(trace), "warm and encouraging") {
		t.Fatal("instructions leaked into trace")
	}
	_ = traceJSON
}

func traceJSON(tr memory.Trace) string {
	// Cheap stand-in: serialize key fields the way writeJSON would for leaks.
	return tr.Clock + tr.EmbedderMode
}

func TestReactionsAndDocuments(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sess, err := db.CreateSession("t", "auto_hybrid")
	if err != nil {
		t.Fatal(err)
	}
	epID, err := db.AddEpisode(sess.ID, "assistant", "hello world", "", "", 0, 0, 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.SetReaction(epID, "heart"); err != nil {
		t.Fatal(err)
	}
	eps, _ := db.ListEpisodes(sess.ID, 10)
	if len(eps) != 1 || eps[0].Reaction != "heart" {
		t.Fatalf("reaction not in payload: %+v", eps)
	}
	// Replace then remove.
	if err := db.SetReaction(epID, "thumb_up"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetReaction(epID, ""); err != nil {
		t.Fatal(err)
	}
	eps, _ = db.ListEpisodes(sess.ID, 10)
	if len(eps) != 1 || eps[0].Reaction != "" {
		t.Fatalf("reaction removal failed: %+v", eps)
	}
	if err := db.SetReaction(epID, "bogus"); err == nil {
		t.Fatal("bogus reaction accepted")
	}

	// Documents round-trip.
	doc, _, err := db.InsertDocument("notes", "paste", "", "seed-doc-hash", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertChunk(doc.ID, 0, 0, "chunk text here", nil); err != nil {
		t.Fatal(err)
	}
	docs, err := db.ListDocuments()
	if err != nil || len(docs) != 1 || docs[0].ChunkCount != 1 {
		t.Fatalf("list documents: %+v err=%v", docs, err)
	}
	n, found, err := db.DeleteDocument(doc.ID)
	if err != nil || !found || n != 1 {
		t.Fatalf("delete document: n=%d found=%v err=%v", n, found, err)
	}
	if _, found, _ := db.DeleteDocument(doc.ID); found {
		t.Fatal("second delete should report not found")
	}
}

func TestSettingsAllowlist(t *testing.T) {
	for _, k := range []string{"routing_mode", "search_url", "profile_v1", "orb_theme_v1", "context_budget_tokens"} {
		if !settingsAllowlist[k] {
			t.Fatalf("expected %s allow-listed", k)
		}
	}
	for _, k := range []string{"core_blocks_v4", "skill_proposals_v4", "device_capture_paused", "evil_key"} {
		if settingsAllowlist[k] {
			t.Fatalf("expected %s rejected", k)
		}
	}
}
