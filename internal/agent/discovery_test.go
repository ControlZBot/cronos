package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDiscoverToolsKeepsCoreAndRanksRelevantCapabilities(t *testing.T) {
	tools := &Tools{}
	got := tools.DiscoverTools("install an Alpine package and run a Linux command", 14)
	names := make(map[string]bool, len(got))
	for _, item := range got {
		names[item.Name] = true
	}
	for _, name := range []string{"tool_search", "linux_exec", "linux_session", "python_exec"} {
		if !names[name] {
			t.Fatalf("core tool %q missing from discovery result: %#v", name, names)
		}
	}
	if len(got) >= len(tools.ListTools()) {
		t.Fatalf("discovery returned the entire registry (%d tools)", len(got))
	}
}

func TestDiscoverToolsIsDeterministic(t *testing.T) {
	tools := &Tools{}
	a := tools.DiscoverTools("search contacts and calendar", 16)
	b := tools.DiscoverTools("search contacts and calendar", 16)
	if len(a) != len(b) {
		t.Fatalf("different result lengths: %d != %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Name != b[i].Name {
			t.Fatalf("non-deterministic result at %d: %q != %q", i, a[i].Name, b[i].Name)
		}
	}
}

func TestPromptCatalogForDoesNotWidenSubagentScope(t *testing.T) {
	tools := &Tools{}
	catalog := tools.promptCatalogFor("Linux build", 20, map[string]bool{"linux_exec": true})
	if !strings.Contains(catalog, "linux_exec") {
		t.Fatalf("allowed tool missing from catalog: %s", catalog)
	}
	for _, forbidden := range []string{"shell_exec", "python_exec", "tool_search"} {
		if strings.Contains(catalog, forbidden) {
			t.Fatalf("discovery widened subagent scope with %q: %s", forbidden, catalog)
		}
	}
}

func TestTopLevelRunAlwaysPerformsRegistryDiscovery(t *testing.T) {
	tools := &Tools{}
	engine := &Engine{
		Tools: tools,
		Complete: func(context.Context, string) (string, error) {
			return `{"name":"__done__","args":{"summary":"Hello."}}`, nil
		},
		MaxSteps: 1,
	}
	run := engine.StartOpts("hello", "chat", StartOptions{Complete: func(context.Context, string) (string, error) {
		return `{"name":"__done__","args":{"summary":"Hello."}}`, nil
	}})
	select {
	case <-run.Done:
	case <-time.After(3 * time.Second):
		t.Fatal("agent run did not finish")
	}
	if run.Status != "done" {
		t.Fatalf("run status = %q", run.Status)
	}
	if len(run.Steps) == 0 || run.Steps[0].Tool != "tool_search" || !run.Steps[0].Success {
		t.Fatalf("first run step was not successful registry discovery: %#v", run.Steps)
	}
	if run.Summary != "Hello." {
		t.Fatalf("run summary = %q", run.Summary)
	}
}

func TestLegacyToolSchemaPreservesPrimitiveTypeHints(t *testing.T) {
	schema := parseLegacyParams(`{"attachment_id":"integer","prompt?":"string","enabled?":"boolean","allow_nested?":false,"limit?":"number"}`)
	var decoded struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema, &decoded); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"attachment_id": "integer",
		"prompt": "string",
		"enabled": "boolean",
		"allow_nested": "boolean",
		"limit": "number",
	} {
		if got := decoded.Properties[name].Type; got != want {
			t.Errorf("%s type = %q, want %q; schema=%s", name, got, want, schema)
		}
	}
}

func TestToolArgumentTypesAreValidated(t *testing.T) {
	contract := ToolContract{
		Name: "image_understand",
		Schema: parseLegacyParams(`{"attachment_id":"integer","prompt?":"string"}`),
	}
	if err := ValidateToolArgs(contract, map[string]any{"attachment_id": float64(42)}); err != nil {
		t.Fatalf("valid integer argument rejected: %v", err)
	}
	if err := ValidateToolArgs(contract, map[string]any{"attachment_id": "42"}); err == nil {
		t.Fatal("string attachment_id unexpectedly passed integer validation")
	}
}
