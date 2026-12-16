package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cognos/internal/store"
)

func TestForgeToolLifecycle(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tools := &Tools{DB: db, DataDir: t.TempDir()}

	manifest := map[string]any{
		"name":        "wordcount",
		"description": "count words in text",
		"parameters":  `{"text":"string"}`,
		"entry":       "main.sh",
		"runtime":     "shell",
		"permissions": []any{"exec"},
		"tests": []any{
			map[string]any{"args": map[string]any{"text": "one two three"}, "expect_substr": "3"},
		},
	}
	script := "#!/bin/sh\ncat | tr ' ' '\\n' | grep -c .\n"
	res, err := tools.Run(context.Background(), "forge_tool", map[string]any{
		"manifest": manifest, "script": script,
	})
	if err != nil {
		t.Fatalf("forge failed: %v\n%s", err, res.Output)
	}
	// Immediately callable.
	out, err := tools.Run(context.Background(), "wordcount", map[string]any{"text": "alpha beta gamma delta"})
	if err != nil {
		t.Fatalf("forged tool call failed: %v\n%s", err, out.Output)
	}
	if !strings.Contains(out.Output, "4") {
		t.Fatalf("expected count 4, got %q", out.Output)
	}
	// Persisted on disk.
	if _, err := os.Stat(filepath.Join(tools.ToolsDir(), "wordcount", "tool.json")); err != nil {
		t.Fatalf("forged tool not persisted: %v", err)
	}
	// Listed in prompt catalog.
	if !strings.Contains(tools.promptCatalog(), "wordcount") {
		t.Fatal("forged tool missing from prompt catalog")
	}
}

func TestForgeRejectsFailingSelfTest(t *testing.T) {
	tools := &Tools{DataDir: t.TempDir()}
	manifest := map[string]any{
		"name": "badtool", "description": "always fails", "entry": "main.sh",
		"runtime": "shell", "permissions": []any{"exec"},
		"tests": []any{
			map[string]any{"args": map[string]any{}, "expect_substr": "never-present"},
		},
	}
	_, err := tools.Run(context.Background(), "forge_tool", map[string]any{
		"manifest": manifest, "script": "#!/bin/sh\necho hello\n",
	})
	if err == nil {
		t.Fatal("forge with failing self-test must be rejected")
	}
	// Not registered.
	if _, err := tools.Run(context.Background(), "badtool", map[string]any{}); err == nil {
		t.Fatal("rejected tool must not be callable")
	}
}

func TestManifestValidation(t *testing.T) {
	bad := []Manifest{
		{Name: "Bad_Name!", Description: "x", Entry: "a.sh", Runtime: "shell", Permissions: []string{"exec"}},
		{Name: "ok", Description: "", Entry: "a.sh", Runtime: "shell", Permissions: []string{"exec"}},
		{Name: "ok", Description: "x", Entry: "../evil.sh", Runtime: "shell", Permissions: []string{"exec"}},
		{Name: "ok", Description: "x", Entry: "a.sh", Runtime: "ruby", Permissions: []string{"exec"}},
		{Name: "forge_tool", Description: "x", Entry: "a.sh", Runtime: "shell", Permissions: []string{"exec"}},
		{Name: "okname", Description: "x", Entry: "a.sh", Runtime: "shell", Permissions: []string{"net"}},
	}
	for i, m := range bad {
		if err := m.Validate(); err == nil {
			t.Fatalf("case %d should be invalid: %+v", i, m)
		}
	}
	good := Manifest{Name: "ok_tool", Description: "x", Entry: "a.sh", Runtime: "python", Permissions: []string{"exec", "net"}}
	if err := good.Validate(); err != nil {
		t.Fatalf("good manifest rejected: %v", err)
	}
}
