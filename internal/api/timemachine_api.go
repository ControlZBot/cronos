// Memory time machine (v3.6): day-window timeline filters, activity
// heat data (counts only), on-this-day anniversaries, and as-of beliefs.
// All read-only, owner-auth only; previews never enter diagnostics.
package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"cognos/internal/store"
)

// parseDayWindow resolves day=YYYY-MM-DD (local day) and since/until
// RFC3339 into an inclusive [start, end) window. Zero bounds = open.
func parseDayWindow(r *http.Request) (start, end time.Time, day string) {
	q := r.URL.Query()
	day = strings.TrimSpace(q.Get("day"))
	if day != "" {
		if t, err := time.ParseInLocation("2006-01-02", day, time.Local); err == nil {
			start = t
			end = t.Add(24 * time.Hour)
			return start, end, day
		}
		day = ""
	}
	if v := q.Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			start = t
		}
	}
	if v := q.Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			end = t
		}
	}
	return start, end, day
}

func inWindow(t, start, end time.Time) bool {
	if !start.IsZero() && t.Before(start) {
		return false
	}
	if !end.IsZero() && !t.Before(end) {
		return false
	}
	return true
}

// memoryActivity GET /api/v1/memory/activity?days=N (default 28, max 90)
// Per-day counts by source. Counts only - no previews.
func (s *Server) memoryActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	days := 28
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			days = n
			if days > 90 {
				days = 90
			}
		}
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start := today.AddDate(0, 0, -(days - 1))
	type bucket struct {
		Day      string `json:"day"`
		Facts    int    `json:"facts"`
		Chunks   int    `json:"chunks"`
		Episodes int    `json:"episodes"`
		Inbox    int    `json:"inbox"`
		Device   int    `json:"device_notifications"`
		Total    int    `json:"total"`
	}
	buckets := map[string]*bucket{}
	order := []string{}
	for i := 0; i < days; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		buckets[d] = &bucket{Day: d}
		order = append(order, d)
	}
	add := func(t time.Time, kind int) {
		if t.Before(start) {
			return
		}
		b, ok := buckets[t.Format("2006-01-02")]
		if !ok {
			return
		}
		switch kind {
		case 0:
			b.Facts++
		case 1:
			b.Chunks++
		case 2:
			b.Episodes++
		case 3:
			b.Inbox++
		case 4:
			b.Device++
		}
		b.Total++
	}
	if rels, err := s.DB.ListRelations(5000, true); err == nil {
		for _, rel := range rels {
			add(store.ParseTS(rel.CreatedAt), 0)
		}
	}
	countSQL := func(query string, kind int) {
		rows, err := s.DB.SQL().Query(query, tsOf(start))
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var at string
			if rows.Scan(&at) == nil {
				add(store.ParseTS(at), kind)
			}
		}
	}
	countSQL(`SELECT created_at FROM chunks WHERE created_at>=?`, 1)
	countSQL(`SELECT created_at FROM episodes WHERE created_at>=?`, 2)
	countSQL(`SELECT created_at FROM notifications WHERE created_at>=?`, 3)
	countSQL(`SELECT posted_at FROM device_notifications WHERE posted_at>=?`, 4)
	out := make([]bucket, 0, len(order))
	for _, d := range order {
		out = append(out, *buckets[d])
	}
	writeJSON(w, 200, map[string]any{"days": days, "items": out})
}

func tsOf(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// memoryOnThisDay GET /api/v1/memory/onthisday
// Facts valid-from today (any earlier year) + episodes same month/day
// in prior years, newest first, capped.
func (s *Server) memoryOnThisDay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	now := time.Now()
	md := now.Format("01-02")
	items := []map[string]any{}
	if rels, err := s.DB.ListRelations(1000, true); err == nil {
		for _, rel := range rels {
			vf := store.ParseTS(rel.ValidFrom)
			if vf.IsZero() {
				vf = store.ParseTS(rel.CreatedAt)
			}
			if !vf.IsZero() && vf.Format("01-02") == md && vf.Year() < now.Year() {
				items = append(items, map[string]any{"kind": "fact", "id": rel.ID, "at": vf.Format(time.RFC3339), "year": vf.Year(), "text": capText(rel.Subject+" "+rel.Predicate+" "+rel.Object, 240)})
			}
		}
	}
	rows, err := s.DB.SQL().Query(`SELECT id,content,created_at FROM episodes
	 WHERE substr(created_at,6,5)=? AND substr(created_at,1,4)!=? AND content!=''
	 ORDER BY created_at DESC LIMIT 20`, md, strconv.Itoa(now.Year()))
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var content, created string
			if rows.Scan(&id, &content, &created) == nil {
				at := store.ParseTS(created)
				items = append(items, map[string]any{"kind": "episode", "id": id, "at": at.Format(time.RFC3339), "year": at.Year(), "text": capText(content, 240)})
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		ai, _ := items[i]["at"].(string)
		aj, _ := items[j]["at"].(string)
		return ai > aj
	})
	if len(items) > 20 {
		items = items[:20]
	}
	writeJSON(w, 200, map[string]any{"items": items, "today": now.Format("2006-01-02")})
}

// memoryAsof GET /api/v1/memory/asof?t=<RFC3339>
// What cognos believed at time T: valid_from <= T < invalidated_at.
func (s *Server) memoryAsof(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	tv := strings.TrimSpace(r.URL.Query().Get("t"))
	if tv == "" {
		writeErr(w, 400, "missing_t", "query ?t=<RFC3339> required")
		return
	}
	t, err := time.Parse(time.RFC3339, tv)
	if err != nil {
		writeErr(w, 400, "bad_t", "t must be RFC3339")
		return
	}
	rels, err := s.DB.ListRelations(5000, true)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	items := []map[string]any{}
	for _, rel := range rels {
		vf := store.ParseTS(rel.ValidFrom)
		if vf.IsZero() {
			vf = store.ParseTS(rel.CreatedAt)
		}
		if vf.IsZero() || vf.After(t) {
			continue
		}
		iv := store.ParseTS(rel.InvalidatedAt)
		if !iv.IsZero() && !iv.After(t) {
			continue
		}
		entry := map[string]any{
			"id": rel.ID, "subject": rel.Subject, "predicate": rel.Predicate, "object": rel.Object,
			"confidence": rel.Confidence, "pinned": rel.Pinned, "provenance": rel.Provenance,
			"since": vf.Format(time.RFC3339),
		}
		if !iv.IsZero() {
			entry["until"] = iv.Format(time.RFC3339)
		}
		items = append(items, entry)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return fmtInt(items[i]["id"]) > fmtInt(items[j]["id"])
	})
	writeJSON(w, 200, map[string]any{"t": t.Format(time.RFC3339), "items": items, "count": len(items)})
}

func fmtInt(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}
