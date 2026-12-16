// v3.1 skills interop: SKILL.md (YAML frontmatter + steps body) import/export
// mapping 1:1 onto cognos's Skill records (name/goal/steps_json).
package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"cognos/internal/store"
)

// skillToMarkdown renders a skill as SKILL.md.
func skillToMarkdown(s store.Skill) string {
	var steps []map[string]any
	_ = json.Unmarshal([]byte(s.StepsJSON), &steps)
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + s.Name + "\n")
	b.WriteString("description: " + s.Goal + "\n")
	if len(steps) > 0 {
		b.WriteString("metadata:\n")
		b.WriteString("  cogos_steps: " + strconvI(len(steps)) + "\n")
	}
	b.WriteString("---\n\n")
	b.WriteString("# " + s.Name + "\n\n")
	b.WriteString(s.Goal + "\n\n## Steps\n\n")
	for i, st := range steps {
		tool, _ := st["tool"].(string)
		args, _ := st["args"].(map[string]any)
		argBytes, _ := json.Marshal(args)
		b.WriteString("- Step " + strconvI(i+1) + ": `" + tool + "` " + string(argBytes) + "\n")
	}
	// Machine round-trip block: exact steps JSON so import is lossless even
	// when a human edited the prose above.
	b.WriteString("\n<!-- cognos:steps-json\n")
	b.WriteString(s.StepsJSON + "\n")
	b.WriteString("-->\n")
	return b.String()
}

func strconvI(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var digits []byte
	for i > 0 {
		digits = append([]byte{byte('0' + i%10)}, digits...)
		i /= 10
	}
	if neg {
		return "-" + string(digits)
	}
	return string(digits)
}

// parseSkillMarkdown parses a SKILL.md (frontmatter + optional steps-json
// comment; falls back to "## Steps" list parsing).
func parseSkillMarkdown(md string) (store.Skill, error) {
	var sk store.Skill
	// Frontmatter.
	if strings.HasPrefix(md, "---\n") {
		end := strings.Index(md[4:], "\n---")
		if end >= 0 {
			fm := md[4 : 4+end]
			for _, line := range strings.Split(fm, "\n") {
				kv := strings.SplitN(line, ":", 2)
				if len(kv) != 2 {
					continue
				}
				k, v := strings.TrimSpace(kv[0]), strings.TrimSpace(kv[1])
				switch k {
				case "name":
					sk.Name = v
				case "description":
					sk.Goal = v
				}
			}
			md = md[4+end+4:]
		}
	}
	// Lossless steps from the comment block when present.
	if i := strings.Index(md, "<!-- cognos:steps-json"); i >= 0 {
		j := strings.Index(md[i:], "-->")
		if j > 0 {
			raw := strings.TrimSpace(md[i+len("<!-- cognos:steps-json") : i+j])
			var steps []map[string]any
			if err := json.Unmarshal([]byte(raw), &steps); err == nil {
				b, _ := json.Marshal(steps)
				sk.StepsJSON = string(b)
				if sk.Goal == "" {
					sk.Goal = sk.Name
				}
				return sk, nil
			}
		}
	}
	// Fallback: parse "- Step N: `tool` {json}" lines.
	var steps []map[string]any
	for _, line := range strings.Split(md, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- Step") {
			continue
		}
		bt1 := strings.Index(line, "`")
		bt2 := strings.LastIndex(line, "`")
		if bt1 < 0 || bt2 <= bt1 {
			continue
		}
		tool := line[bt1+1 : bt2]
		argsText := strings.TrimSpace(line[bt2+1:])
		args := map[string]any{}
		if strings.HasPrefix(argsText, "{") {
			_ = json.Unmarshal([]byte(argsText), &args)
		}
		steps = append(steps, map[string]any{"tool": tool, "args": args})
	}
	b, _ := json.Marshal(steps)
	sk.StepsJSON = string(b)
	if sk.Name == "" {
		sk.Name = "imported-skill"
	}
	if sk.Goal == "" {
		sk.Goal = sk.Name
	}
	return sk, nil
}

// skillExport GET /api/v1/skills/{name}/export.md
func (s *Server) skillExport(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
	skills, err := s.DB.ListSkills()
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	for _, sk := range skills {
		if sk.Name == name {
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			w.Header().Set("Content-Disposition", "attachment; filename=\"SKILL.md\"")
			_, _ = w.Write([]byte(skillToMarkdown(sk)))
			return
		}
	}
	writeErr(w, 404, "not_found", "skill not found: "+name)
}

// skillImport POST /api/v1/skills/import — body: SKILL.md text (or JSON {markdown}).
func (s *Server) skillImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	body, err := readAllLimited(r, 1<<20)
	if err != nil {
		writeErr(w, 400, "bad_upload", err.Error())
		return
	}
	md := string(body)
	// Accept {"markdown":"..."} JSON too.
	if strings.HasPrefix(strings.TrimSpace(md), "{") {
		var j struct {
			Markdown string `json:"markdown"`
		}
		if json.Unmarshal(body, &j) == nil && j.Markdown != "" {
			md = j.Markdown
		}
	}
	sk, err := parseSkillMarkdown(md)
	if err != nil || sk.Name == "" {
		writeErr(w, 400, "bad_skill", "could not parse SKILL.md (name required in frontmatter)")
		return
	}
	id, err := s.DB.UpsertSkill(sk)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	registerBuiltinSkills(s)
	writeJSON(w, 200, map[string]any{"id": id, "name": sk.Name, "goal": sk.Goal})
}

func readAllLimited(r *http.Request, max int64) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, max+1))
}
