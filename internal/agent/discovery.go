package agent

import (
	"sort"
	"strings"
)

// discoveryCoreTools are always visible to a top-level run. They provide
// registry expansion, memory/web access, the full Linux environment, and
// basic file/Python operations without injecting the complete registry.
var discoveryCoreTools = map[string]bool{
	"tool_search": true,
	"memory_search": true,
	"web_search": true,
	"linux_exec": true,
	"linux_session": true,
	"shell_exec": true,
	"python_exec": true,
	"file_read": true,
	"file_list": true,
}

// DiscoverTools performs deterministic, local registry discovery. It does
// not invoke a model or execute a tool; callers can run it on every message
// without network access or meaningful runtime overhead.
func (t *Tools) DiscoverTools(query string, limit int) []ToolInfo {
	if limit < 1 {
		limit = 12
	}
	if limit > 40 {
		limit = 40
	}
	all := t.ListTools()
	q := strings.ToLower(strings.TrimSpace(query))
	tokens := strings.FieldsFunc(q, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	type scored struct {
		info  ToolInfo
		score int
	}
	ranked := make([]scored, 0, len(all))
	for _, ti := range all {
		name := strings.ToLower(ti.Name)
		desc := strings.ToLower(ti.Description + " " + ti.Parameters + " " + string(ti.Schema))
		score := 0
		if q != "" {
			if strings.Contains(name, q) {
				score += 12
			}
			for _, token := range tokens {
				if len(token) < 2 {
					continue
				}
				if name == token {
					score += 10
				} else if strings.Contains(name, token) {
					score += 6
				}
				if strings.Contains(desc, token) {
					score += 2
				}
			}
		}
		if discoveryCoreTools[ti.Name] {
			score += 1
		}
		ranked = append(ranked, scored{info: ti, score: score})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].info.Name < ranked[j].info.Name
	})
	out := make([]ToolInfo, 0, limit)
	seen := make(map[string]bool, limit)
	// Keep the small operational baseline present, then fill remaining slots
	// with query-ranked capabilities. Linux remains a first-class option.
	for _, ti := range all {
		if discoveryCoreTools[ti.Name] && len(out) < limit {
			out = append(out, ti)
			seen[ti.Name] = true
		}
	}
	for _, item := range ranked {
		if len(out) >= limit {
			break
		}
		if item.score <= 0 || seen[item.info.Name] {
			continue
		}
		out = append(out, item.info)
		seen[item.info.Name] = true
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// promptCatalogFor renders a compact per-run tool set. A non-nil allowed set
// is an isolation boundary for subagents and is never widened by discovery.
func (t *Tools) promptCatalogFor(query string, limit int, allowed map[string]bool) string {
	var b strings.Builder
	discovered := t.DiscoverTools(query, limit)
	// A non-nil allowed set belongs to a delegated child. Preserve its exact
	// grant set even when a permitted tool is not among the top-level hits.
	if allowed != nil {
		discovered = t.ListTools()
	}
	for _, ti := range discovered {
		if allowed != nil && !allowed[ti.Name] {
			continue
		}
		if ti.Risk != "" {
			_, _ = b.WriteString("- " + ti.Name + " [" + ti.Risk + "] " + ti.Parameters + " — " + ti.Description + "\n")
		} else if ti.Parameters != "" {
			_, _ = b.WriteString("- " + ti.Name + " " + ti.Parameters + " — " + ti.Description + "\n")
		} else {
			_, _ = b.WriteString("- " + ti.Name + " — " + ti.Description + "\n")
		}
	}
	return b.String()
}
