// Memory trust center (v3.5): unified timeline, provenance drawer,
// capture controls, recall feedback, forget + prune.
package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"cognos/internal/store"
)

type timelineRow struct {
	Kind      string    `json:"kind"`
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Source    string    `json:"source"`
	Preview   string    `json:"preview"`
	SessionID int64     `json:"session_id,omitempty"`
	Read      *bool     `json:"read,omitempty"`
	Handled   *bool     `json:"handled,omitempty"`
}

func parseBeforeParam(r *http.Request) time.Time {
	v := r.URL.Query().Get("before")
	if v == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t
	}
	return time.Time{}
}

func clampLimit(r *http.Request, def, max int) int {
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > max {
				return max
			}
			return n
		}
	}
	return def
}

// memoryTimeline GET /api/v1/memory/timeline?kind=&limit=&before=&day=&since=&until=
func (s *Server) memoryTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	limit := clampLimit(r, 40, 200)
	before := parseBeforeParam(r)
	winStart, winEnd, winDay := parseDayWindow(r)
	var rows []timelineRow
	want := func(k string) bool { return kind == "" || kind == "all" || kind == k }
	cutoff := func(t time.Time) bool {
		if !before.IsZero() && !t.Before(before) {
			return false
		}
		return inWindow(t, winStart, winEnd)
	}

	if want("fact") {
		rels, err := s.DB.ListRelations(limit, true)
		if err == nil {
			for _, rel := range rels {
				at := store.ParseTS(rel.CreatedAt)
				if !cutoff(at) {
					continue
				}
				rows = append(rows, timelineRow{Kind: "fact", ID: rel.ID, At: at, Source: "graph", Preview: capText(rel.Subject+" "+rel.Predicate+" "+rel.Object, 240)})
			}
		}
	}
	if want("chunk") {
		var n int
		q := "SELECT id,text,created_at,COALESCE(episode_id,0) FROM chunks WHERE 1=1"
		args := []any{}
		if !before.IsZero() {
			q += " AND created_at<?"
			args = append(args, before.UTC().Format("2006-01-02T15:04:05Z"))
		}
		if !winStart.IsZero() {
			q += " AND created_at>=?"
			args = append(args, winStart.UTC().Format("2006-01-02T15:04:05Z"))
		}
		if !winEnd.IsZero() {
			q += " AND created_at<?"
			args = append(args, winEnd.UTC().Format("2006-01-02T15:04:05Z"))
		}
		q += " ORDER BY created_at DESC, id DESC LIMIT ?"
		args = append(args, limit)
		rws, err := s.DB.SQL().Query(q, args...)
		if err == nil {
			defer rws.Close()
			for rws.Next() {
				var id, ep int64
				var text, created string
				if rws.Scan(&id, &text, &created, &ep) == nil {
					src := "vault chunk"
					if ep > 0 {
						src = "episode chunk"
					}
					rows = append(rows, timelineRow{Kind: "chunk", ID: id, At: store.ParseTS(created), Source: src, Preview: capText(text, 240), SessionID: ep})
				}
				_ = n
			}
		}
	}
	if want("episode") {
		var q = "SELECT id,session_id,role,content,created_at FROM episodes WHERE role IN ('user','assistant') AND content!=''"
		args := []any{}
		if !before.IsZero() {
			q += " AND created_at<?"
			args = append(args, before.UTC().Format("2006-01-02T15:04:05Z"))
		}
		if !winStart.IsZero() {
			q += " AND created_at>=?"
			args = append(args, winStart.UTC().Format("2006-01-02T15:04:05Z"))
		}
		if !winEnd.IsZero() {
			q += " AND created_at<?"
			args = append(args, winEnd.UTC().Format("2006-01-02T15:04:05Z"))
		}
		q += " ORDER BY created_at DESC, id DESC LIMIT ?"
		args = append(args, limit)
		rws, err := s.DB.SQL().Query(q, args...)
		if err == nil {
			defer rws.Close()
			for rws.Next() {
				var id, sess int64
				var role, content, created string
				if rws.Scan(&id, &sess, &role, &content, &created) == nil {
					rows = append(rows, timelineRow{Kind: "episode", ID: id, At: store.ParseTS(created), Source: "chat:" + role, Preview: capText(content, 240), SessionID: sess})
				}
			}
		}
	}
	if want("notification") {
		if ns, err := s.DB.ListNotifications(limit, false); err == nil {
			for _, n := range ns {
				at := store.ParseTS(n.CreatedAt)
				if !cutoff(at) {
					continue
				}
				rows = append(rows, timelineRow{Kind: "notification", ID: n.ID, At: at, Source: "cognos inbox", Preview: capText(n.Title, 240), Read: &n.Read})
			}
		}
	}
	if want("device_notification") {
		if ds, err := s.DB.ListDeviceNotifications(limit); err == nil {
			for _, n := range ds {
				if !cutoff(n.PostedAt) {
					continue
				}
				read, handled := s.DB.DeviceNotifState(n.ID)
				rows = append(rows, timelineRow{Kind: "device_notification", ID: n.ID, At: n.PostedAt, Source: n.Pkg, Preview: capText(n.Title+" - "+n.Text, 240), Read: &read, Handled: &handled})
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].At.After(rows[j].At) })
	if len(rows) > limit {
		rows = rows[:limit]
	}
	window := map[string]any{}
	if winDay != "" {
		window["day"] = winDay
	}
	if !winStart.IsZero() {
		window["since"] = winStart.Format(time.RFC3339)
	}
	if !winEnd.IsZero() {
		window["until"] = winEnd.Format(time.RFC3339)
	}
	writeJSON(w, 200, map[string]any{"items": rows, "kind": kind, "limit": limit, "window": window})
}

// memorySource GET /api/v1/memory/source?type=fact|chunk|episode|notification|device_notification&id=N
func (s *Server) memorySource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if id <= 0 || kind == "" {
		writeErr(w, 400, "bad_params", "type and id required")
		return
	}
	up, down := s.DB.MemoryFeedbackCounts(kind, id)
	out := map[string]any{"kind": kind, "id": id, "feedback": map[string]any{"up": up, "down": down}}
	switch kind {
	case "fact":
		rel, err := s.DB.GetRelationByID(id)
		if err != nil || rel == nil {
			writeErr(w, 404, "not_found", "fact not found")
			return
		}
		out["fact"] = map[string]any{
			"subject": rel.Subject, "predicate": rel.Predicate, "object": rel.Object,
			"confidence": rel.Confidence, "salience": rel.Salience, "access_count": rel.AccessCount,
			"pinned": rel.Pinned, "provenance": rel.Provenance, "provenance_episode_id": rel.ProvenanceEpisode,
			"valid_from": rel.ValidFrom, "invalidated_at": rel.InvalidatedAt, "created_at": rel.CreatedAt,
		}
	case "chunk":
		var text, created, tag string
		var ep, doc int64
		if err := s.DB.SQL().QueryRow(`SELECT text,COALESCE(episode_id,0),COALESCE(document_id,0),created_at,COALESCE(embedding_tag,'') FROM chunks WHERE id=?`, id).Scan(&text, &ep, &doc, &created, &tag); err != nil {
			writeErr(w, 404, "not_found", "chunk not found")
			return
		}
		chunkOut := map[string]any{"preview": capText(text, 2000), "episode_id": ep, "document_id": doc, "created_at": created, "embedding_tag": tag}
		// v3.7 why-recall: latest episode trace that recalled this chunk,
		// with the ranks the trace actually recorded. Absent ⇒ field omitted.
		if why := s.whyRecalledChunk(id); why != nil {
			chunkOut["why_recalled"] = why
		}
		out["chunk"] = chunkOut
	case "episode":
		var sess int64
		var role, content, created, traceJSON string
		if err := s.DB.SQL().QueryRow(`SELECT session_id,role,content,created_at,context_trace_json FROM episodes WHERE id=?`, id).Scan(&sess, &role, &content, &created, &traceJSON); err != nil {
			writeErr(w, 404, "not_found", "episode not found")
			return
		}
		epOut := map[string]any{"session_id": sess, "role": role, "preview": capText(content, 2000), "created_at": created}
		if why := parseTraceRecall(traceJSON); why != nil {
			epOut["recall"] = why
		}
		out["episode"] = epOut
	case "notification":
		var title, body, knd, created string
		var rd int
		if err := s.DB.SQL().QueryRow(`SELECT title,body,kind,read,created_at FROM notifications WHERE id=?`, id).Scan(&title, &body, &knd, &rd, &created); err != nil {
			writeErr(w, 404, "not_found", "notification not found")
			return
		}
		out["notification"] = map[string]any{"title": title, "preview": capText(body, 1000), "kind": knd, "read": rd != 0, "created_at": created}
	case "device_notification":
		var pkg, title, text, posted string
		if err := s.DB.SQL().QueryRow(`SELECT pkg,title,text,posted_at FROM device_notifications WHERE id=?`, id).Scan(&pkg, &title, &text, &posted); err != nil {
			writeErr(w, 404, "not_found", "device notification not found")
			return
		}
		read, handled := s.DB.DeviceNotifState(id)
		out["device_notification"] = map[string]any{"pkg": pkg, "title": title, "preview": capText(text, 1000), "posted_at": posted, "read": read, "handled": handled}
	default:
		writeErr(w, 400, "bad_type", "type must be fact|chunk|episode|notification|device_notification")
		return
	}
	writeJSON(w, 200, out)
}

// memoryFeedback POST /api/v1/memory/feedback {kind,target_id,verdict,note?}
func (s *Server) memoryFeedback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		Kind     string `json:"kind"`
		TargetID int64  `json:"target_id"`
		Verdict  int    `json:"verdict"`
		Note     string `json:"note,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if body.TargetID <= 0 || (body.Verdict != 1 && body.Verdict != -1) {
		writeErr(w, 400, "bad_feedback", "target_id and verdict (+1/-1) required")
		return
	}
	if err := s.DB.RecordMemoryFeedback(body.Kind, body.TargetID, body.Verdict, body.Note); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	up, down := s.DB.MemoryFeedbackCounts(body.Kind, body.TargetID)
	s.audit("memory_feedback", map[string]any{"kind": body.Kind, "target_id": body.TargetID, "verdict": body.Verdict})
	writeJSON(w, 200, map[string]any{"ok": true, "up": up, "down": down})
}

// captureState is the shared GET/POST response shape (v3.7 adds
// timed fields; paused/muted_packages stay for compatibility).
func (s *Server) captureState() map[string]any {
	out := map[string]any{"paused": s.DB.DeviceCapturePaused(), "muted_packages": s.DB.MutedPackages()}
	mutes := []map[string]any{}
	for _, p := range s.DB.MutedPackages() {
		mutes = append(mutes, map[string]any{"package": p, "indefinite": true})
	}
	for p, t := range s.DB.TimedMutes() {
		mutes = append(mutes, map[string]any{"package": p, "indefinite": false, "expiry": t.Format(time.RFC3339)})
	}
	out["mutes"] = mutes
	if s.DB.DeviceCapturePaused() {
		if t := s.DB.DeviceCapturePausedUntil(); !t.IsZero() && t.After(time.Now()) {
			out["paused_until"] = t.Format(time.RFC3339)
		}
	}
	return out
}

// memoryCapture GET/POST capture state + mutes.
// POST {paused?, pause_preset?: 1h|tonight|tomorrow|indefinite, mutes?,
//
//	timed_mute?: {package, preset}} — given fields only.
func (s *Server) memoryCapture(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.captureState())
	case http.MethodPost:
		var body struct {
			Paused      *bool    `json:"paused,omitempty"`
			PausePreset string   `json:"pause_preset,omitempty"`
			Mutes       []string `json:"mutes,omitempty"`
			TimedMute   *struct {
				Package string `json:"package"`
				Preset  string `json:"preset,omitempty"`
				Minutes int    `json:"minutes,omitempty"`
			} `json:"timed_mute,omitempty"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		now := time.Now()
		if body.Paused != nil {
			if err := s.DB.SetDeviceCapturePaused(*body.Paused); err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			// Resume clears expiry; pause without a preset is indefinite.
			_ = s.DB.SetDeviceCapturePausedUntil(time.Time{})
			if *body.Paused && body.PausePreset != "" {
				exp := timedMutePreset(body.PausePreset, now)
				_ = s.DB.SetDeviceCapturePausedUntil(exp)
			}
			s.audit("device_capture_paused", map[string]any{"paused": *body.Paused, "preset": body.PausePreset})
		}
		if body.TimedMute != nil && strings.TrimSpace(body.TimedMute.Package) != "" {
			exp := timedMutePreset(body.TimedMute.Preset, now)
			if body.TimedMute.Minutes > 0 {
				exp = now.Add(time.Duration(body.TimedMute.Minutes) * time.Minute)
			}
			if err := s.DB.SetTimedMute(body.TimedMute.Package, exp); err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			s.audit("device_timed_mute_set", map[string]any{"package": body.TimedMute.Package, "expiry": exp.Format(time.RFC3339)})
		}
		if body.Mutes != nil {
			stored, err := s.DB.SetMutedPackages(body.Mutes)
			if err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			s.audit("device_mutes_set", map[string]any{"count": len(stored)})
			writeJSON(w, 200, s.captureState())
			return
		}
		writeJSON(w, 200, s.captureState())
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// memoryForget POST /api/v1/memory/forget {package} - deletes device rows
// for that package. Facts derived from episodes are NOT rewritten (labelled).
func (s *Server) memoryForget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		Package string `json:"package"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if strings.TrimSpace(body.Package) == "" {
		writeErr(w, 400, "bad_package", "package required")
		return
	}
	n, err := s.DB.ForgetDevicePackage(body.Package)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("memory_forget_package", map[string]any{"package": body.Package, "deleted": n})
	writeJSON(w, 200, map[string]any{"ok": true, "deleted": n, "note": "Device notifications deleted. Facts learned from chats are unchanged."})
}

// memoryPrune POST /api/v1/memory/prune {retention_days} - deletes aged rows.
func (s *Server) memoryPrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		RetentionDays int `json:"retention_days"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if body.RetentionDays <= 0 {
		writeErr(w, 400, "bad_retention", "retention_days > 0 required")
		return
	}
	cutoff := time.Now().Add(-time.Duration(body.RetentionDays) * 24 * time.Hour)
	dn, err1 := s.DB.PruneDeviceNotificationsOlderThan(cutoff)
	in, err2 := s.DB.PruneNotificationsOlderThan(cutoff)
	if err1 != nil || err2 != nil {
		writeErr(w, 500, "db_error", "prune failed")
		return
	}
	s.audit("memory_prune", map[string]any{"retention_days": body.RetentionDays, "device_deleted": dn, "inbox_deleted": in})
	writeJSON(w, 200, map[string]any{"ok": true, "device_deleted": dn, "inbox_deleted": in, "retention_days": body.RetentionDays})
}

var _ = store.DeviceSignals{}
