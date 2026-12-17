package agent

import (
	"strings"
	"testing"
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
