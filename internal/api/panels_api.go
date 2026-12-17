package api

// Final UI pass HTTP surface: episode reactions (tapbacks), documents
// list/delete (RAG knowledge panel), profile read/write (settings key
// profile_v1 with validation), and the settings allow-list.

import (
	"net/http"
	"strconv"
	"strings"

	"cognos/internal/store"
)

// ---------- reactions ----------

// episodesDispatch fans out /api/v1/episodes/{id}/... sub-paths:
//
//	.../reaction    → tapback writes (final UI pass)
//	.../sensitivity → sensitivity flags (existing)
//
// Registered once on the /api/v1/episodes/ pattern (Go mux forbids
// duplicate patterns).
func (s *Server) episodesDispatch(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/reaction") {
		s.episodeReaction(w, r)
		return
	}
	s.episodeSensitivity(w, r)
}

// POST /api/v1/episodes/{id}/reaction {reaction:"heart"|...|""}
func (s *Server) episodeReaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// api/v1/episodes/{id}/reaction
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
		Reaction string `json:"reaction"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if err := s.DB.SetReaction(id, body.Reaction); err != nil {
		writeErr(w, 400, "bad_reaction", err.Error())
		return
	}
	s.audit("episode_reaction", map[string]any{"episode_id": id, "reaction": body.Reaction})
	writeJSON(w, 200, map[string]any{"episode_id": id, "reaction": body.Reaction, "ok": true})
}

// ---------- documents ----------

// GET /api/v1/documents → [DocumentInfo]
// DELETE /api/v1/documents/{id} → {deleted_chunks, ann_rebuild_hint}
func (s *Server) documents(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// api/v1/documents[/{id}]
	if len(parts) >= 4 && r.Method == "DELETE" {
		id, err := strconv.ParseInt(parts[3], 10, 64)
		if err != nil {
			writeErr(w, 400, "bad_id", "document id must be numeric")
			return
		}
		n, found, err := s.DB.DeleteDocument(id)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		if !found {
			writeErr(w, 404, "not_found", "document not found")
			return
		}
		s.audit("document_deleted", map[string]any{"document_id": id, "chunks": n})
		writeJSON(w, 200, map[string]any{
			"id": id, "deleted_chunks": n, "ok": true,
			"ann_rebuild_hint": "chunk embeddings removed may leave stale ANN entries; POST /api/v1/embeddings/ann/rebuild to refresh",
		})
		return
	}
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	rows, err := s.DB.ListDocuments()
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, rows)
}

// ---------- profile ----------

// GET  /api/v1/profile → Profile (defaults when unset)
// POST /api/v1/profile {assistant_name,tone,instructions} → saved Profile
func (s *Server) profileHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		writeJSON(w, 200, s.DB.GetProfile())
	case "POST":
		var body store.Profile
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		saved, err := s.DB.SetProfile(body)
		if err != nil {
			writeErr(w, 400, "bad_profile", err.Error())
			return
		}
		s.audit("profile_set", map[string]any{"name": saved.AssistantName, "tone": saved.Tone})
		writeJSON(w, 200, saved)
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}
