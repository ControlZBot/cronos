package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"cognos/internal/store"
)

// ---------- Cronos Stage 5: Trust grants + pending decisions ----------
//
// GET    /api/v1/trust              grants + high-access + pending count
// POST   /api/v1/trust/grant        {scope} — remember a grant
// POST   /api/v1/trust/revoke       {scope} — remove a grant
// POST   /api/v1/trust/high-access  {enabled} — global toggle
// GET    /api/v1/decisions?status=pending&limit=50
// POST   /api/v1/decisions/{id}/answer  {status, answer}
// POST   /api/v1/questionnaire      {title, questions, kind, scope, session_id, episode_id}
//                                   → persisted decision + block payload

func (s *Server) trustOverview(w http.ResponseWriter, r *http.Request) {
	grants := s.DB.TrustGrants()
	pending, _ := s.DB.ListPendingDecisions("pending", 1)
	writeJSON(w, 200, map[string]any{
		"grants":        grants,
		"high_access":   s.DB.GetSettingBool("cronos_high_access", false),
		"pending_count": len(pending),
		"note":          "Grants are per tool+context (scope) and persist until revoked. Irreversible external actions still need your exact instruction or a covering grant.",
	})
}

func (s *Server) trustGrant(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope string `json:"scope"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	scope := strings.TrimSpace(body.Scope)
	if scope == "" {
		writeErr(w, 400, "missing_scope", "scope required (e.g. github:write or tool:shell_exec)")
		return
	}
	if err := s.DB.GrantTrust(scope); err != nil {
		writeErr(w, 500, "trust_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"granted": true, "scope": scope, "grants": s.DB.TrustGrants()})
}

func (s *Server) trustRevoke(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope string `json:"scope"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	scope := strings.TrimSpace(body.Scope)
	if scope == "" {
		writeErr(w, 400, "missing_scope", "scope required")
		return
	}
	if err := s.DB.RevokeTrust(scope); err != nil {
		writeErr(w, 500, "trust_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"revoked": true, "scope": scope, "grants": s.DB.TrustGrants()})
}

func (s *Server) trustHighAccess(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	if err := s.DB.SetSettingBool("cronos_high_access", body.Enabled); err != nil {
		writeErr(w, 500, "trust_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"high_access": body.Enabled})
}

func (s *Server) decisionsList(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	rows, err := s.DB.ListPendingDecisions(status, limit)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if rows == nil {
		rows = []store.PendingDecision{}
	}
	writeJSON(w, 200, map[string]any{"decisions": rows})
}

func (s *Server) decisionAnswer(w http.ResponseWriter, r *http.Request) {
	// Path: /api/v1/decisions/{id}/answer
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/decisions/")
	rest = strings.TrimSuffix(rest, "/answer")
	id, err := strconv.ParseInt(strings.Trim(rest, "/"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "bad_id", "numeric decision id required")
		return
	}
	var body struct {
		Status string          `json:"status"`
		Answer json.RawMessage `json:"answer"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	status := strings.TrimSpace(body.Status)
	if status == "" {
		status = "answered"
	}
	ans := string(body.Answer)
	if ans == "" {
		ans = "{}"
	}
	if err := s.DB.AnswerPendingDecision(id, status, ans); err != nil {
		writeErr(w, 400, "decision_error", err.Error())
		return
	}
	// Remembering a grant from an approval answer is explicit: the
	// client sends scope + remember=true inside the answer payload.
	var ansMap map[string]any
	_ = json.Unmarshal(body.Answer, &ansMap)
	if ansMap != nil && ansMap["remember"] == true {
		if scope, ok := ansMap["scope"].(string); ok && strings.TrimSpace(scope) != "" {
			_ = s.DB.GrantTrust(strings.TrimSpace(scope))
		}
	}
	writeJSON(w, 200, map[string]any{"answered": true, "id": id, "status": status})
}

// ---------- Cronos Stage 6: explicit Local/API mode ----------

// GET  /api/v1/mode   {mode: local|api|auto, effective}
// POST /api/v1/mode   {mode} — persists cronos_mode (Settings switch).
func (s *Server) modeOverview(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"mode":      string(s.Router.CronosModeSetting()),
		"effective": string(s.Router.EffectiveMode()),
		"note":      "Local serves only on-device providers; API serves only cloud providers. Fallback across the boundary is always labelled in the trace.",
	})
}

func (s *Server) modeSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	m := strings.ToLower(strings.TrimSpace(body.Mode))
	if m != "local" && m != "api" && m != "auto" {
		writeErr(w, 400, "bad_mode", "mode must be local, api, or auto")
		return
	}
	if err := s.DB.SetSetting("cronos_mode", m); err != nil {
		writeErr(w, 500, "mode_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"mode": m, "effective": string(s.Router.EffectiveMode())})
}

func (s *Server) questionnaireCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title     string                  `json:"title"`
		Kind      string                  `json:"kind"`
		Scope     string                  `json:"scope"`
		SessionID int64                   `json:"session_id"`
		EpisodeID int64                   `json:"episode_id"`
		Questions []QuestionnaireQuestion `json:"questions"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	block, err := BuildQuestionnaire(body.Title, body.Questions)
	if err != nil {
		writeErr(w, 400, "invalid_questionnaire", err.Error())
		return
	}
	kind := strings.TrimSpace(body.Kind)
	if kind == "" {
		kind = "questionnaire"
	}
	payload, _ := json.Marshal(block)
	id, err := s.DB.CreatePendingDecision(kind, body.Scope, body.Title, string(payload), body.SessionID, body.EpisodeID)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	block["decision_id"] = id
	writeJSON(w, 200, map[string]any{"decision_id": id, "block": block})
}
