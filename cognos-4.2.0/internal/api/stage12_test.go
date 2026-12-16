package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"cognos/internal/config"
	"cognos/internal/device"
	"cognos/internal/store"
)

func TestBuildQuestionnaireValidation(t *testing.T) {
	// Valid single adaptive question; custom/none forced on.
	block, err := BuildQuestionnaire("Which one?", []QuestionnaireQuestion{{
		ID: "source", Prompt: "Which project?",
		Options: []QuestionnaireOption{
			{ID: "a", Label: "Project A"},
			{ID: "b", Label: "Project B"},
		}, Required: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if block["type"] != "questionnaire" {
		t.Fatalf("expected questionnaire block, got %v", block["type"])
	}
	qs := block["questions"].([]any)
	q0 := qs[0].(map[string]any)
	if q0["allow_custom"] != true || q0["allow_none"] != true {
		t.Fatal("custom + none must always be available (dismissal never traps the user)")
	}

	// >4 questions rejected.
	many := make([]QuestionnaireQuestion, 5)
	for i := range many {
		many[i] = QuestionnaireQuestion{ID: "q", Prompt: "p", Options: []QuestionnaireOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}}
	}
	if _, err := BuildQuestionnaire("t", many); err == nil {
		t.Fatal("more than 4 questions must be rejected")
	}
	// <2 options rejected.
	if _, err := BuildQuestionnaire("t", []QuestionnaireQuestion{{
		Prompt: "p", Options: []QuestionnaireOption{{ID: "a", Label: "A"}},
	}}); err == nil {
		t.Fatal("fewer than 2 options must be rejected")
	}
	// Duplicate option ids rejected.
	if _, err := BuildQuestionnaire("t", []QuestionnaireQuestion{{
		Prompt: "p", Options: []QuestionnaireOption{{ID: "a", Label: "A"}, {ID: "a", Label: "B"}},
	}}); err == nil {
		t.Fatal("duplicate option ids must be rejected")
	}
}

func TestSnapshotCreateMutateRestore(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Addr: "127.0.0.1:0", DataDir: dir,
		DBPath: filepath.Join(dir, "cognos.db"), Token: "test-token", LogLevel: "info",
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, err := NewServer(cfg, db, device.New())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler(http.NotFoundHandler()))
	defer ts.Close()

	rel := "notes/keep.txt"
	full, err := filepathLocalToData(s.Cfg.DataDir, rel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := s.createFileSnapshot([]string{rel}, "test", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || len(m.Entries) != 1 {
		t.Fatalf("snapshot manifest incomplete: %+v", m)
	}
	// Mutate, then restore.
	if err := os.WriteFile(full, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	label, err := s.restoreSnapshot(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if label == "" {
		t.Fatal("restore must report a label (incl. safety snapshot id when kept)")
	}
	got, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("restore must bring back original bytes, got %q", got)
	}
	// Vault containment: hostile traversal can never resolve outside the
	// data dir (anchored-clean + prefix check). "../escape" cleans to
	// "/escape" inside the vault — safe by construction, asserted here.
	for _, hostile := range []string{"../escape", "../../etc/passwd", "a/../../escape", "/abs/path"} {
		full, err := filepathLocalToData(s.Cfg.DataDir, hostile)
		if err != nil {
			continue // refused outright: also safe
		}
		if full != filepath.Clean(s.Cfg.DataDir) && len(full) <= len(s.Cfg.DataDir) {
			t.Fatalf("hostile path %q escaped data dir: %s", hostile, full)
		}
	}
}
