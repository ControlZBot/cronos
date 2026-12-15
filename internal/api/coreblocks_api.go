package api

// v4 Stage C HTTP surface: core blocks (working memory) + skill proposals
// (procedural memory). Approving a proposal creates the skill AND
// re-registers it as a callable tool; rejecting leaves a permanent record.

import (
	"net/http"
	"strings"
)

// GET  /api/v1/memory/core-blocks        → {blocks:[...], cap_chars}
// POST /api/v1/memory/core-blocks        {name,text} → updated block
func (s *Server) coreBlocks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		writeJSON(w, 200, map[string]any{"blocks": s.DB.ListCoreBlocks(), "cap_chars": 2000})
	case "POST":
		var body struct {
			Name string `json:"name"`
			Text string `json:"text"`
		}
		if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
			writeErr(w, 400, "bad_request", "name required")
			return
		}
		blk, err := s.DB.SetCoreBlock(body.Name, body.Text)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("core_block_set", map[string]any{"name": blk.Name, "chars": len(blk.Text)})
		writeJSON(w, 200, map[string]any{"block": blk})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// GET  /api/v1/skills/proposals          → {proposals:[...]}
// POST /api/v1/skills/proposals/{name}/approve|reject
func (s *Server) skillProposals(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api","v1","skills","proposals", name?, action?]
	if len(parts) >= 6 {
		name := parts[4]
		action := parts[5]
		if r.Method != "POST" {
			writeErr(w, 405, "method_not_allowed", r.Method)
			return
		}
		approve := action == "approve"
		if action != "approve" && action != "reject" {
			writeErr(w, 404, "not_found", "action must be approve|reject")
			return
		}
		found, err := s.DB.ResolveSkillProposal(name, approve)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		if !found {
			writeErr(w, 404, "not_found", "proposal not found")
			return
		}
		s.audit("skill_proposal_resolved", map[string]any{"name": name, "approved": approve})
		if approve {
			registerBuiltinSkills(s)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "name": name, "approved": approve})
		return
	}
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	writeJSON(w, 200, map[string]any{"proposals": s.DB.ListSkillProposals()})
}
