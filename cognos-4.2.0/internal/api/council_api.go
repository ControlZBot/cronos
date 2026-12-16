package api

// v4.1 council auto-trigger settings: GET/POST /api/v1/agent/council-settings
// {mode: "off"|"on_disagreement"} — default off; writes audited.

import (
	"net/http"
	"strings"

	"cognos/internal/store"
)

func (s *Server) councilSettingsHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"settings": s.DB.GetCouncilAutoSettings()})
	case http.MethodPost:
		var body struct {
			Mode string `json:"mode"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		mode := strings.ToLower(strings.TrimSpace(body.Mode))
		if mode != "off" && mode != "on_disagreement" {
			writeErr(w, 400, "bad_mode", "mode must be off|on_disagreement")
			return
		}
		if err := s.DB.SetCouncilAutoSettings(store.CouncilAutoSettings{Mode: mode}); err != nil {
			writeErr(w, 500, "save_failed", err.Error())
			return
		}
		s.audit("council_auto_set", map[string]any{"mode": mode})
		writeJSON(w, 200, map[string]any{"ok": true, "settings": s.DB.GetCouncilAutoSettings()})
	default:
		writeErr(w, 405, "method_not_allowed", "GET|POST only")
	}
}
