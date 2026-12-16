package api

// Privacy receipts (v3.7): counts/metadata only — capture state,
// source/package counts, active mutes with expiry, recent
// forget/prune audit metadata, and deletion preflight counts.
// Owner-auth only; never part of diagnostics export.

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"cognos/internal/store"
)

// privacySummary GET /api/v1/memory/privacy?days=7|28|90 (default 28)
func (s *Server) privacySummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	days := 28
	switch strings.TrimSpace(r.URL.Query().Get("days")) {
	case "7":
		days = 7
	case "90":
		days = 90
	}
	now := time.Now()
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)

	paused := s.DB.DeviceCapturePaused()
	var pausedUntil *time.Time
	if paused {
		if t := s.DB.DeviceCapturePausedUntil(); !t.IsZero() && t.After(now) {
			pausedUntil = &t
		}
	}
	mutes := []map[string]any{}
	for _, p := range s.DB.MutedPackages() {
		mutes = append(mutes, map[string]any{"package": p, "expiry": nil, "indefinite": true})
	}
	timed := s.DB.TimedMutes()
	keys := make([]string, 0, len(timed))
	for p := range timed {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	for _, p := range keys {
		mutes = append(mutes, map[string]any{"package": p, "expiry": timed[p].Format(time.RFC3339), "indefinite": false})
	}

	byPkg := map[string]int{}
	deviceTotal := 0
	if devs, err := s.DB.ListDeviceNotifications(500); err == nil {
		for _, n := range devs {
			if n.PostedAt.After(cutoff) {
				deviceTotal++
				byPkg[n.Pkg]++
			}
		}
	}
	inboxCount := 0
	if ns, err := s.DB.ListNotifications(500, false); err == nil {
		for _, n := range ns {
			if store.ParseTS(n.CreatedAt).After(cutoff) {
				inboxCount++
			}
		}
	}
	factsCount := 0
	if rels, err := s.DB.ListRelations(5000, true); err == nil {
		for _, rel := range rels {
			if store.ParseTS(rel.CreatedAt).After(cutoff) {
				factsCount++
			}
		}
	}

	recent := []map[string]any{}
	if entries, err := s.DB.ListAudit(50); err == nil {
		for _, e := range entries {
			if e.Action == "memory_forget_package" || e.Action == "memory_prune" || e.Action == "device_mutes_set" || e.Action == "device_capture_paused" {
				recent = append(recent, map[string]any{"action": e.Action, "at": e.CreatedAt})
				if len(recent) >= 10 {
					break
				}
			}
		}
	}

	resp := map[string]any{
		"days":   days,
		"paused": paused,
		"mutes":  mutes,
		"counts": map[string]any{
			"device_notifications": deviceTotal,
			"by_package":           byPkg,
			"inbox":                inboxCount,
			"facts":                factsCount,
		},
		"recent_actions": recent,
		"generated_at":   now.Format(time.RFC3339),
	}
	if pausedUntil != nil {
		resp["paused_until"] = pausedUntil.Format(time.RFC3339)
	}
	writeJSON(w, 200, resp)
}

// memoryPreflight GET /api/v1/memory/preflight?package=X&retention_days=N
func (s *Server) memoryPreflight(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	pkg := strings.TrimSpace(r.URL.Query().Get("package"))
	now := time.Now()
	resp := map[string]any{"generated_at": now.Format(time.RFC3339)}
	if pkg != "" {
		n := 0
		if devs, err := s.DB.ListDeviceNotifications(500); err == nil {
			for _, d := range devs {
				if d.Pkg == pkg {
					n++
				}
			}
		}
		resp["forget"] = map[string]any{"package": pkg, "device_notifications": n,
			"note": "Facts learned from chats are unchanged."}
	}
	if v := strings.TrimSpace(r.URL.Query().Get("retention_days")); v != "" {
		if days, err := strconv.Atoi(v); err == nil && days > 0 {
			cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
			devN, inboxN := 0, 0
			if devs, err := s.DB.ListDeviceNotifications(500); err == nil {
				for _, d := range devs {
					if d.PostedAt.Before(cutoff) {
						devN++
					}
				}
			}
			if ns, err := s.DB.ListNotifications(500, false); err == nil {
				for _, n := range ns {
					if n.Read && store.ParseTS(n.CreatedAt).Before(cutoff) {
						inboxN++
					}
				}
			}
			resp["prune"] = map[string]any{"retention_days": days, "device_notifications": devN, "inbox_read": inboxN,
				"cutoff": cutoff.Format(time.RFC3339)}
		}
	}
	writeJSON(w, 200, resp)
}

// timedMutePreset resolves a preset name to an expiry (zero = indefinite).
func timedMutePreset(name string, now time.Time) time.Time {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "1h":
		return now.Add(time.Hour)
	case "tonight":
		t := time.Date(now.Year(), now.Month(), now.Day(), 21, 0, 0, 0, now.Location())
		if !t.After(now) {
			t = t.Add(24 * time.Hour)
		}
		return t
	case "tomorrow":
		t := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, now.Location())
		t = t.Add(24 * time.Hour)
		if !t.After(now) {
			t = t.Add(24 * time.Hour)
		}
		return t
	default:
		return time.Time{}
	}
}
