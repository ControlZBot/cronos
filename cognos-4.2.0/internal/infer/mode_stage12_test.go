package infer

import (
	"path/filepath"
	"testing"

	"cognos/internal/store"
)

func modeTestRouter(t *testing.T) (*Router, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &Router{DB: db}, db
}

func seedModeProvider(t *testing.T, db *store.DB, name, kind string) {
	t.Helper()
	seedProvider(t, db, name, kind, "http://127.0.0.1:1/v1", 100)
}

func TestCronosModeSelectionLocalNeverCloud(t *testing.T) {
	r, db := modeTestRouter(t)
	seedModeProvider(t, db, "localy", "local")
	seedModeProvider(t, db, "cloudy", "cloud")
	if err := db.SetSetting("cronos_mode", "local"); err != nil {
		t.Fatal(err)
	}
	res := r.ResolveMode(RoleChat, true, false)
	if len(res.Providers) != 1 || res.Providers[0].Name != "localy" {
		t.Fatalf("local mode must serve only local, got %+v", res.Providers)
	}
	if res.FallbackLabel != "" {
		t.Fatalf("no fallback expected, got %q", res.FallbackLabel)
	}
}

func TestCronosModeSelectionAPIOnlyCloud(t *testing.T) {
	r, db := modeTestRouter(t)
	seedModeProvider(t, db, "localy", "local")
	seedModeProvider(t, db, "cloudy", "cloud")
	if err := db.SetSetting("cronos_mode", "api"); err != nil {
		t.Fatal(err)
	}
	res := r.ResolveMode(RoleChat, true, false)
	if len(res.Providers) != 1 || res.Providers[0].Name != "cloudy" {
		t.Fatalf("api mode must serve only cloud, got %+v", res.Providers)
	}
}

func TestCronosModeFallbackIsLabelled(t *testing.T) {
	r, db := modeTestRouter(t)
	seedModeProvider(t, db, "cloudy", "cloud") // no local provider at all
	if err := db.SetSetting("cronos_mode", "local"); err != nil {
		t.Fatal(err)
	}
	res := r.ResolveMode(RoleChat, true, false)
	if len(res.Providers) != 1 || res.Providers[0].Name != "cloudy" {
		t.Fatalf("labelled fallback should serve cloud, got %+v", res.Providers)
	}
	if res.FallbackLabel == "" {
		t.Fatal("fallback across mode boundary must be labelled, never silent")
	}
}

func TestCronosModeSensitiveNeverFallsBack(t *testing.T) {
	r, db := modeTestRouter(t)
	seedModeProvider(t, db, "cloudy", "cloud")
	if err := db.SetSetting("cronos_mode", "local"); err != nil {
		t.Fatal(err)
	}
	res := r.ResolveMode(RoleChat, true, true)
	if len(res.Providers) != 0 {
		t.Fatalf("sensitive payload must never fall back to cloud, got %+v", res.Providers)
	}
	if res.BlockedReason == "" || res.QuestionnaireKind != "mode_switch" {
		t.Fatalf("expected blocked+questionnaire, got %+v", res)
	}
}

func TestCronosModePerRequestOverrideWins(t *testing.T) {
	r, db := modeTestRouter(t)
	seedModeProvider(t, db, "localy", "local")
	seedModeProvider(t, db, "cloudy", "cloud")
	if err := db.SetSetting("cronos_mode", "local"); err != nil {
		t.Fatal(err)
	}
	r.ModeOverride = "cloud_only"
	res := r.ResolveMode(RoleChat, true, false)
	if len(res.Providers) != 1 || res.Providers[0].Name != "cloudy" {
		t.Fatalf("per-request override must win, got %+v", res.Providers)
	}
}
