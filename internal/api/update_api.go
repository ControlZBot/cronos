// Self-update endpoints: check / stage / status.
package api

import (
	"context"
	"net/http"
	"time"

	"cognos/internal/update"
	"cognos/internal/version"
)

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rel, err := update.Check(ctx)
	if err != nil {
		writeJSON(w, 200, map[string]any{
			"current": version.Version, "update_available": false,
			"error": err.Error(),
		})
		return
	}
	asset := update.PlatformAsset(rel)
	resp := map[string]any{
		"current":          version.Version,
		"latest":           rel.TagName,
		"name":             rel.Name,
		"notes":            rel.Body,
		"url":              rel.HTMLURL,
		"update_available": update.IsNewer(rel.TagName, version.Version),
		"staged":           update.HasStagedUpdate(),
		"asset":            nil,
	}
	if asset != nil {
		resp["asset"] = map[string]any{"name": asset.Name, "size": asset.Size}
	}
	writeJSON(w, 200, resp)
}

func (s *Server) updateStage(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	rel, err := update.Check(ctx)
	if err != nil {
		writeErr(w, 502, "check_failed", err.Error())
		return
	}
	if !update.IsNewer(rel.TagName, version.Version) {
		writeJSON(w, 200, map[string]any{"staged": false, "reason": "already at latest (" + version.Version + ")"})
		return
	}
	res, err := update.Stage(ctx, s.DL, rel)
	if err != nil {
		writeErr(w, 502, "stage_failed", err.Error())
		return
	}
	s.audit("update_stage", map[string]any{"tag": res.ReleaseTag, "verified": res.Verified, "path": res.Path})
	s.notify("Update staged", "cognos "+res.ReleaseTag+" downloaded ("+res.Verified+"). Restart cognos to apply.", "update")
	writeJSON(w, 201, res)
}

func (s *Server) updateStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	writeJSON(w, 200, map[string]any{
		"current":     version.Version,
		"staged":      update.HasStagedUpdate(),
		"staged_path": update.StagedPath(),
	})
}
