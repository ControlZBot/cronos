// Privacy endpoints: redaction preview, episode sensitivity flags.
package api

import (
	"net/http"
	"strconv"
	"strings"

	"cognos/internal/memory"
)

// POST /api/v1/privacy/redact-preview {text} → redacted text + hit counts.
// Shows exactly what would leave the device for a cloud provider.
func (s *Server) redactPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if len(body.Text) > 200_000 {
		body.Text = body.Text[:200_000]
	}
	redacted, hits := memory.Redact(body.Text)
	writeJSON(w, 200, map[string]any{"redacted": redacted, "hits": hits})
}

// POST /api/v1/episodes/{id}/sensitivity {sensitive: bool}
func (s *Server) episodeSensitivity(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// api/v1/episodes/{id}/sensitivity
	if len(parts) < 5 {
		writeErr(w, 404, "not_found", "episode id required")
		return
	}
	id, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "episode id must be numeric")
		return
	}
	var body struct {
		Sensitive bool `json:"sensitive"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if err := s.DB.SetEpisodeSensitivity(id, body.Sensitive); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("episode_sensitivity", map[string]any{"episode": id, "sensitive": body.Sensitive})
	writeJSON(w, 200, map[string]any{"episode_id": id, "sensitive": body.Sensitive})
}
