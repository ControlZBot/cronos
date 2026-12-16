package api

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/memory"
	"cognos/internal/store"
)

func TestCoreBlocksAndProposals(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Defaults exist and are empty.
	blocks := db.ListCoreBlocks()
	if len(blocks) != 3 {
		t.Fatalf("expected 3 default blocks, got %d", len(blocks))
	}
	// Set + read-back (capped).
	if _, err := db.SetCoreBlock("user_model", "Prefers dark mode, works nights."); err != nil {
		t.Fatal(err)
	}
	if txt := db.CoreBlocksText(); !strings.Contains(txt, "works nights") {
		t.Fatalf("core text missing: %q", txt)
	}
	// Pack includes core section with trace entry.
	_, user, trace, err := memory.Pack(db, memory.PackInput{
		BudgetTokens: 4000, Query: "hello", System: "sys",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(user, "Core memory") || !strings.Contains(user, "works nights") {
		t.Fatalf("packed payload missing core blocks: %.300s", user)
	}
	found := false
	for _, sec := range trace.Sections {
		if sec.Name == "core_blocks" {
			found = true
		}
	}
	if !found {
		t.Fatalf("trace missing core_blocks section: %+v", trace.Sections)
	}
	// Proposal lifecycle: propose → resolve approve creates skill.
	if err := db.ProposeSkill(store.SkillProposal{Name: "demo-skill", Goal: "demo goal", StepsJSON: "[]", RunID: "run-1"}); err != nil {
		t.Fatal(err)
	}
	if len(db.ListSkillProposals()) != 1 {
		t.Fatal("proposal not listed")
	}
	ok, err := db.ResolveSkillProposal("demo-skill", true)
	if err != nil || !ok {
		t.Fatalf("resolve approve: ok=%v err=%v", ok, err)
	}
	skills, _ := db.ListSkills()
	foundSkill := false
	for _, sk := range skills {
		if sk.Name == "demo-skill" {
			foundSkill = true
		}
	}
	if !foundSkill {
		t.Fatal("approved proposal did not create skill")
	}
}

func TestProactiveJournalGating(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := db.GetProactiveSettings()
	if s.Level != "digest" || s.MaxInterrupt != 3 {
		t.Fatalf("defaults: %+v", s)
	}
	// Record + count interrupts same-day.
	_, _ = db.RecordProactiveDecision(store.ProactiveDecision{At: time.Now(), Reason: "test", Title: "T", Outcome: "interrupt", Score: 0.9})
	n, _ := db.ProactiveInterruptsToday()
	if n < 1 {
		t.Fatalf("interrupts today=%d", n)
	}
	// Mute is sticky.
	_ = db.MuteProactiveReason("calendar_soon")
	if !db.ProactiveReasonMuted("calendar_soon") {
		t.Fatal("mute not recorded")
	}
	rows, _ := db.ListProactiveJournal(10)
	if len(rows) == 0 || rows[0].Outcome != "interrupt" {
		t.Fatalf("journal rows=%+v", rows)
	}
}

func TestTierForParams(t *testing.T) {
	cases := map[string]string{
		"0.5B": "scout", "1.5B": "scout", "3B": "scout",
		"7B": "main", "8B": "main", "14B": "heavy",
	}
	for p, want := range cases {
		got, _, _ := tierForParams(p)
		if got != want {
			t.Fatalf("tier(%q)=%q want %q", p, got, want)
		}
	}
	// Every tier label must disclose estimation (honesty contract).
	for p := range cases {
		_, tokS, _ := tierForParams(p)
		if !strings.Contains(strings.ToLower(tokS), "estimate") && !strings.Contains(strings.ToLower(tokS), "vary") {
			// note carries the estimate wording for default branch; tokS for
			// known tiers contains "estimate" or "varies".
			if !strings.Contains(strings.ToLower(tokS), "varies") {
				t.Fatalf("tier %q tokS lacks estimate disclaimer: %q", p, tokS)
			}
		}
	}
}
