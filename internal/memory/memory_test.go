package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cognos/internal/store"
)

func TestHeuristicExtractPort(t *testing.T) {
	ex := HeuristicExtract("The cognos daemon listens on port 8080. We decided to use Go for the daemon. Remember to fix the thermal banner.")
	var found bool
	for _, f := range ex.Facts {
		if f.Predicate == "listens_on_port" && f.Object == "8080" {
			found = true
		}
		if f.Confidence > 0.6 {
			t.Fatalf("heuristic confidence must cap at 0.6, got %v", f.Confidence)
		}
	}
	if !found {
		t.Fatalf("port fact missing: %+v", ex.Facts)
	}
	if len(ex.Decisions) == 0 {
		t.Fatal("decision missing")
	}
	if len(ex.OpenTasks) == 0 {
		t.Fatal("open task missing")
	}
}

func TestRedactCorpus(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		check func(string) bool
	}{
		{"sk", "key is sk-1234567890abcdefXYZ end", func(s string) bool { return !strings.Contains(s, "1234567890abcdefXYZ") && strings.Contains(s, "…") }},
		{"bearer", "Authorization: Bearer abcdef0123456789tokenzz", func(s string) bool { return !strings.Contains(s, "abcdef0123456789tokenzz") }},
		{"ghp", "tok ghp_abcdefghijklmnopqrstuvwxyz0123456789", func(s string) bool { return !strings.Contains(s, "ghp_abcdefghij") }},
		{"pem", "-----BEGIN RSA PRIVATE KEY-----\nMIIsecret\n-----END RSA PRIVATE KEY-----", func(s string) bool { return !strings.Contains(s, "MIIsecret") && strings.Contains(s, "▓▓▓") }},
		{"privpath", "see /data/data/com.termux/files/home/notes.txt please", func(s string) bool { return !strings.Contains(s, "com.termux") && strings.Contains(s, "notes.txt") }},
		{"lowentropy", "pad aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa end", func(s string) bool { return strings.Contains(s, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") }},
		{"plain", "the quick brown fox jumps over the lazy dog", func(s string) bool { return s == "the quick brown fox jumps over the lazy dog" }},
	}
	for _, c := range cases {
		out, hits := Redact(c.in)
		if !c.check(out) {
			t.Errorf("%s: redaction failed: %q hits=%v", c.name, out, hits)
		}
	}
}

func TestExtractLLMRepair(t *testing.T) {
	calls := 0
	ex := func(ctx context.Context, prompt string) (string, error) {
		calls++
		if calls == 1 {
			return "```json\n{not json at all}\n```", nil
		}
		return `{"facts":[{"subject":"svc","predicate":"version_is","object":"2.0","kind":"value","confidence":0.9}],"decisions":[],"preferences":[],"open_tasks":[],"entities":[]}`, nil
	}
	ext, err := ExtractLLM(context.Background(), "svc version 2.0", ex)
	if err != nil {
		t.Fatal(err)
	}
	if len(ext.Facts) != 1 || ext.Facts[0].Object != "2.0" {
		t.Fatalf("repair failed: %+v", ext)
	}
	if calls != 2 {
		t.Fatalf("expected 1 repair retry, calls=%d", calls)
	}
}

func TestConsolidateContradictionE2E(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL().Close()
	svc := &Service{DB: db} // heuristic only
	sess, _ := db.CreateSession("s", "")
	ep1 := &store.Episode{SessionID: sess.ID, Role: "user", Content: "cognos listens on port 8080 now"}
	_ = db.AppendEpisode(ep1)
	if _, err := svc.ConsolidateSession(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
	ep2 := &store.Episode{SessionID: sess.ID, Role: "user", Content: "actually cognos listens on port 9090 now"}
	_ = db.AppendEpisode(ep2)
	if _, err := svc.ConsolidateSession(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
	all, err := db.ListRelations(50, true)
	if err != nil {
		t.Fatal(err)
	}
	var active, invalidated int
	for _, r := range all {
		if r.Predicate != "listens_on_port" {
			continue
		}
		if r.InvalidatedAt == "" {
			active++
			if r.Object != "9090" {
				t.Fatalf("active port=%q want 9090", r.Object)
			}
		} else {
			invalidated++
		}
	}
	if active != 1 || invalidated != 1 {
		t.Fatalf("active=%d invalidated=%d want 1/1 (all=%+v)", active, invalidated, all)
	}
	// Idempotent: re-consolidate processes nothing new.
	n, err := svc.ConsolidateSession(context.Background(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("re-consolidate processed %d, want 0 (cursor)", n)
	}
}

func TestPackerBudgetAndDrops(t *testing.T) {
	var turns []store.Episode
	long := strings.Repeat("word ", 400) // ~500 tokens each
	for i := 0; i < 12; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		turns = append(turns, store.Episode{ID: int64(i + 1), Role: role, Content: long})
	}
	_, user, trace, err := Pack(nil, PackInput{
		BudgetTokens: 2000, Query: "hello", RecentTurns: turns, MaxRecent: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, s := range trace.Sections {
		total += s.Tokens
	}
	if total > 2000+600 { // allow one oversized newest turn kept whole
		t.Fatalf("packed %d tokens over budget 2000 (sections=%+v)", total, trace.Sections)
	}
	if len(trace.DroppedTurns) == 0 {
		t.Fatal("dropped turns must be listed in trace")
	}
	if !strings.Contains(user, "user:") {
		t.Fatal("packed user payload missing conversation")
	}
}

// TestPackerRollover39 (v3.9): with no graph/rag/summary sections, unused
// allocation rolls into recent turns — history must use most of the budget
// instead of being capped at a fixed slice.
func TestPackerRollover39(t *testing.T) {
	turn := "alpha beta gamma delta "
	var turns []store.Episode
	for i := 0; i < 10; i++ {
		turns = append(turns, store.Episode{ID: int64(i + 1), Role: "user", Content: strings.Repeat(turn, 20)}) // ~120 tokens each
	}
	_, _, trace, err := Pack(nil, PackInput{
		BudgetTokens: 2000, Query: "hello", RecentTurns: turns, MaxRecent: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	recent := 0
	for _, s := range trace.Sections {
		if s.Name == "recent_turns" {
			recent = s.Tokens
		}
	}
	// Rollover keeps ≥8 of 10 turns (~960 tokens); a fixed-slice cap would
	// keep far fewer. Budget ceiling still respected.
	if recent < 800 {
		t.Fatalf("rollover: recent_turns=%d tokens, want ≥800 (sections=%+v)", recent, trace.Sections)
	}
	if trace.BudgetTokens != 2000 {
		t.Fatalf("budget=%d want 2000", trace.BudgetTokens)
	}
}
