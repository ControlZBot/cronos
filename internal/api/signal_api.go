package api

// Signal inbox (v3.7): deterministic, explainable priority scoring for
// cognos inbox notifications and captured device notifications. No LLM
// in the default path. Scores are computed on read from stored rows +
// package rules (feedback), never persisted per-item, so they stay
// honest as time/context changes.

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"cognos/internal/store"
)

const signalRulesSetting = "signal_rules"

type signalRule struct {
	Key         string `json:"key"` // device pkg or inbox kind
	Important   int    `json:"important"`
	Unimportant int    `json:"unimportant"`
	UpdatedAt   string `json:"updated_at"`
}

func (s *Server) signalRules() map[string]signalRule {
	out := map[string]signalRule{}
	v, ok := s.DB.GetSetting(signalRulesSetting)
	if !ok {
		return out
	}
	var list []signalRule
	if json.Unmarshal([]byte(v), &list) == nil {
		for _, r := range list {
			out[r.Key] = r
		}
	}
	return out
}

func (s *Server) saveSignalRule(key string, important bool) (signalRule, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		key = "unknown"
	}
	rules := s.signalRules()
	r := rules[key]
	r.Key = key
	if important {
		r.Important++
	} else {
		r.Unimportant++
	}
	r.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	rules[key] = r
	list := []signalRule{}
	for _, v := range rules {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	b, _ := json.Marshal(list)
	err := s.DB.SetSetting(signalRulesSetting, string(b))
	return r, err
}

func (s *Server) resetSignalRules() error {
	return s.DB.SetSetting(signalRulesSetting, "[]")
}

// signalInput is one scorable item.
type signalInput struct {
	Kind       string // notification|device_notification
	ID         int64
	Title      string
	Body       string
	Pkg        string // device pkg; "cognos" for inbox
	NotifKind  string // inbox kind (info|...)
	Read       bool
	Handled    bool
	At         time.Time
	MutedPkg   bool
	AwayWindow bool
	Repeat     int // same-pkg/kind items in last 24h (incl. self)
}

type signalScore struct {
	Score   int      `json:"priority_score"`
	Band    string   `json:"priority_band"` // now|soon|later|quiet
	Reasons []string `json:"priority_reasons"`
	RuleKey string   `json:"rule_key,omitempty"`
}

// scoreSignal is pure/deterministic. now + quietActive are injected for tests.
func scoreSignal(in signalInput, rule *signalRule, now time.Time, quietActive bool) signalScore {
	score := 10
	reasons := []string{}
	add := func(pts int, reason string) {
		score += pts
		if pts != 0 && reason != "" {
			reasons = append(reasons, reason)
		}
	}
	// v3.9 continuous recency (replaces coarse tiers, monotonic, capped):
	// minutes → +30 decaying with 2h half-life; ≥24h → −5.
	age := now.Sub(in.At)
	if age < 0 {
		age = 0
	}
	hours := age.Hours()
	if hours >= 24 {
		add(-5, "older")
	} else {
		pts := int(30 * expNeg(hours/2.0))
		if age < 15*time.Minute {
			pts = 30
		}
		add(pts, "recent")
	}
	if !in.Read && !in.Handled {
		add(15, "unread")
	}
	// Repetition (v3.9 reduced): promos repeat too, so the boost is now
	// mild and capped — feedback below is the real correction.
	switch {
	case in.Repeat >= 5:
		add(8, "repeated_sender")
	case in.Repeat >= 3:
		add(5, "repeated_sender")
	case in.Repeat == 2:
		add(3, "repeated_sender")
	}
	if in.AwayWindow {
		add(10, "away_window")
	}
	if in.MutedPkg {
		add(-40, "package_muted")
	}
	// Urgent inbox kinds (failing jobs etc. surface as notifications).
	switch in.NotifKind {
	case "error", "failed", "alert":
		add(25, "needs_attention")
	case "away_brief":
		add(8, "away_brief")
	}
	if rule != nil {
		// v3.9 diminishing returns: ±10·ln(1+|net|), capped at ±30.
		// 1 verdict ≈ ±7, 3 ≈ ±14, 10 ≈ ±24, 50 ≈ ±30 (asymptotic, no
		// instant permanent lock-in like the old linear-until-clamp).
		net := rule.Important - rule.Unimportant
		if net != 0 {
			pts := int(10 * ln1p(float64(absInt(net))))
			if pts > 30 {
				pts = 30
			}
			if net > 0 {
				add(pts, "you_marked_similar_important")
			} else {
				add(-pts, "you_marked_similar_unimportant")
			}
		}
	}
	if in.Handled {
		score -= 60
		reasons = append(reasons, "handled")
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	band := "later"
	switch {
	case in.Handled:
		band = "later"
	case score >= 65:
		band = "now"
	case score >= 40:
		band = "soon"
	}
	// Quiet hours batch everything below urgent. Needs-attention items
	// stay visible (soon) rather than vanishing, but never "now".
	if quietActive && band != "later" {
		if strings.Contains(strings.Join(reasons, ","), "needs_attention") {
			band = "soon"
			if !containsStr(reasons, "quiet_hours") {
				reasons = append(reasons, "quiet_hours")
			}
		} else {
			band = "quiet"
			reasons = append(reasons, "quiet_hours")
		}
	}
	if len(reasons) == 0 {
		reasons = []string{"low_signal"}
	}
	return signalScore{Score: score, Band: band, Reasons: reasons}
}

// expNeg/ln1p are thin wrappers over math for readability at call sites.
func expNeg(x float64) float64 { return math.Exp(-x) }

func ln1p(x float64) float64 { return math.Log1p(x) }

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// bandPrecision computes, per band over rule verdicts, the fraction of
// Important verdicts. It uses the stored rules (Important/Unimportant
// counts) — a calibration readout, not a new capture surface.
func bandPrecision(rules map[string]signalRule) map[string]any {
	out := map[string]any{}
	for _, band := range []string{"now", "soon", "later"} {
		_ = band
	}
	// Aggregate ALL rules' verdicts as the precision proxy (rules are
	// scored items' sources; band split needs per-item verdicts which we
	// do not persist — verdicts ARE per-rule, so precision = imp/(total)).
	imp, unimp := 0, 0
	for _, r := range rules {
		imp += r.Important
		unimp += r.Unimportant
	}
	total := imp + unimp
	prec := 0.0
	if total > 0 {
		prec = float64(imp) / float64(total)
	}
	out["important"] = imp
	out["unimportant"] = unimp
	out["precision"] = prec
	out["note"] = "verdict precision across rules (bands 65/40 unchanged unless this drifts)"
	return out
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func clampScore(score int) int {
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return score
}

// repeatCounts counts items per key within the last 24h of `now`.
func repeatCounts[T any](items []T, atOf func(T) time.Time, keyOf func(T) string, now time.Time) map[string]int {
	out := map[string]int{}
	cutoff := now.Add(-24 * time.Hour)
	for _, it := range items {
		at := atOf(it)
		if !at.IsZero() && at.Before(cutoff) {
			continue
		}
		out[keyOf(it)]++
	}
	return out
}

// awayWindowBounds returns the last off->on window (zero if unknown).
func (s *Server) awayWindowBounds() (time.Time, time.Time, bool) {
	sec := s.awaySection()
	if sec["status"] != "ok" {
		return time.Time{}, time.Time{}, false
	}
	offStr, _ := sec["last_screen_off_at"].(string)
	onStr, _ := sec["last_screen_on_at"].(string)
	off, _ := time.Parse(time.RFC3339, offStr)
	on, _ := time.Parse(time.RFC3339, onStr)
	if off.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	if on.IsZero() || !on.After(off) {
		on = time.Now()
	}
	return off, on, true
}

func inAwayWindow(t time.Time, off, on time.Time, ok bool) bool {
	return ok && t.After(off) && !t.After(on)
}

// scoredNotification enriches one inbox row with its signal score.
func (s *Server) scoreInboxNotification(n store.Notification, rules map[string]signalRule, repeats map[string]int, off, on time.Time, awayOK bool, now time.Time, quiet bool) map[string]any {
	key := "inbox:" + n.Kind
	if n.Kind == "" {
		key = "inbox:info"
	}
	var rule *signalRule
	if r, ok := rules[key]; ok {
		rr := r
		rule = &rr
	}
	at := store.ParseTS(n.CreatedAt)
	sc := scoreSignal(signalInput{
		Kind: "notification", ID: n.ID, Title: n.Title, Body: n.Body, Pkg: "cognos",
		NotifKind: n.Kind, Read: n.Read, Handled: n.Read, At: at,
		AwayWindow: inAwayWindow(at, off, on, awayOK),
		Repeat:     repeats[key],
	}, rule, now, quiet)
	out := map[string]any{
		"id": n.ID, "title": n.Title, "body": n.Body, "kind": n.Kind, "read": n.Read,
		"created_at": n.CreatedAt, "pkg": "cognos",
		"priority_score": sc.Score, "priority_band": sc.Band, "priority_reasons": sc.Reasons,
	}
	if rule != nil {
		out["rule_key"] = key
	}
	return out
}

// scoredDeviceNotification enriches one device row with its signal score.
func (s *Server) scoreDeviceNotification(n store.DeviceNotification, rules map[string]signalRule, repeats map[string]int, off, on time.Time, awayOK bool, now time.Time, quiet bool) map[string]any {
	key := "pkg:" + n.Pkg
	var rule *signalRule
	if r, ok := rules[key]; ok {
		rr := r
		rule = &rr
	}
	read, handled := s.DB.DeviceNotifState(n.ID)
	sc := scoreSignal(signalInput{
		Kind: "device_notification", ID: n.ID, Title: n.Title, Body: n.Text, Pkg: n.Pkg,
		Read: read, Handled: handled, At: n.PostedAt,
		MutedPkg:   s.DB.IsPackageMuted(n.Pkg),
		AwayWindow: inAwayWindow(n.PostedAt, off, on, awayOK),
		Repeat:     repeats[key],
	}, rule, now, quiet)
	out := map[string]any{
		"id": n.ID, "pkg": n.Pkg, "title": n.Title, "text": n.Text,
		"posted_at": n.PostedAt.Format(time.RFC3339),
		"read":      read, "handled": handled,
		"priority_score": sc.Score, "priority_band": sc.Band, "priority_reasons": sc.Reasons,
	}
	if rule != nil {
		out["rule_key"] = key
	}
	return out
}

// groupKeyOf extracts the grouping key (pkg for device, kind for inbox).
func groupKeyOf(kind string, item map[string]any) string {
	if kind == "device_notification" {
		if p, _ := item["pkg"].(string); p != "" {
			return p
		}
		return "unknown"
	}
	if k, _ := item["kind"].(string); k != "" {
		return "inbox:" + k
	}
	return "inbox:info"
}

// groupSummary is an extractive one-liner from stored titles only.
func groupSummary(kind string, items []map[string]any) string {
	if len(items) == 0 {
		return ""
	}
	newest := items[0]
	title, _ := newest["title"].(string)
	if title == "" {
		title = "(no title)"
	}
	if kind == "device_notification" {
		pkg, _ := newest["pkg"].(string)
		return fmt.Sprintf("%d from %s · newest: %s", len(items), pkg, capText(title, 100))
	}
	return fmt.Sprintf("%d inbox item(s) · newest: %s", len(items), capText(title, 100))
}

// groupItems collapses scored rows by group key, newest first within/between.
func groupItems(kind string, items []map[string]any) []map[string]any {
	order := []string{}
	groups := map[string][]map[string]any{}
	for _, it := range items {
		k := groupKeyOf(kind, it)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], it)
	}
	out := []map[string]any{}
	for _, k := range order {
		g := groups[k]
		unread := 0
		handled := 0
		for _, it := range g {
			if r, _ := it["read"].(bool); !r {
				unread++
			}
			if h, _ := it["handled"].(bool); h {
				handled++
			}
		}
		top := g[0]
		out = append(out, map[string]any{
			"key": k, "count": len(g), "unread": unread, "handled": handled,
			"newest": top, "items": g, "summary": groupSummary(kind, g),
			"priority_score": top["priority_score"], "priority_band": top["priority_band"],
			"priority_reasons": top["priority_reasons"],
		})
	}
	return out
}

// signalPayload builds the enriched inbox+device payload (shared by the
// list endpoints and Today). bandFilter "" = all.
func (s *Server) signalPayload(bandFilter string) (inbox []map[string]any, device []map[string]any, groups map[string]any, counts map[string]int) {
	now := time.Now()
	quiet := s.quietHoursActive()
	rules := s.signalRules()
	off, on, awayOK := s.awayWindowBounds()

	ns, _ := s.DB.ListNotifications(100, false)
	inRepeats := repeatCounts(ns, func(n store.Notification) time.Time { return store.ParseTS(n.CreatedAt) },
		func(n store.Notification) string {
			k := n.Kind
			if k == "" {
				k = "info"
			}
			return "inbox:" + k
		}, now)
	inbox = []map[string]any{}
	for _, n := range ns {
		it := s.scoreInboxNotification(n, rules, inRepeats, off, on, awayOK, now, quiet)
		if bandFilter == "" || it["priority_band"] == bandFilter {
			inbox = append(inbox, it)
		}
	}
	counts = map[string]int{"now": 0, "soon": 0, "later": 0, "quiet": 0}
	for _, it := range inbox {
		if b, ok := it["priority_band"].(string); ok {
			counts[b]++
		}
	}

	devs, _ := s.DB.ListDeviceNotifications(100)
	devRepeats := repeatCounts(devs, func(n store.DeviceNotification) time.Time { return n.PostedAt },
		func(n store.DeviceNotification) string { return "pkg:" + n.Pkg }, now)
	device = []map[string]any{}
	for _, n := range devs {
		it := s.scoreDeviceNotification(n, rules, devRepeats, off, on, awayOK, now, quiet)
		if bandFilter == "" || it["priority_band"] == bandFilter {
			device = append(device, it)
		}
	}
	for _, it := range device {
		if b, ok := it["priority_band"].(string); ok {
			cnt, _ := counts[b]
			counts[b] = cnt + 1
		}
	}

	// Sort each list: band rank (now>soon>later>quiet), then score desc, then newest.
	rank := map[string]int{"now": 0, "soon": 1, "later": 2, "quiet": 3}
	sortScored := func(list []map[string]any) {
		sort.SliceStable(list, func(i, j int) bool {
			bi, _ := list[i]["priority_band"].(string)
			bj, _ := list[j]["priority_band"].(string)
			if rank[bi] != rank[bj] {
				return rank[bi] < rank[bj]
			}
			si, _ := list[i]["priority_score"].(int)
			sj, _ := list[j]["priority_score"].(int)
			if si != sj {
				return si > sj
			}
			ai, _ := list[i]["id"].(int64)
			aj, _ := list[j]["id"].(int64)
			return ai > aj
		})
	}
	sortScored(inbox)
	sortScored(device)

	groups = map[string]any{
		"inbox":               groupItems("notification", inbox),
		"device_notification": groupItems("device_notification", device),
	}
	return inbox, device, groups, counts
}

// signalHTTP GET /api/v1/notifications/signal?band=now|soon|later|quiet
// One enriched payload for the Auto deck + Today signal section.
func (s *Server) signalHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	band := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("band")))
	inbox, device, groups, counts := s.signalPayload(band)
	rules := s.signalRules()
	ruleList := []signalRule{}
	for _, v := range rules {
		ruleList = append(ruleList, v)
	}
	sort.Slice(ruleList, func(i, j int) bool { return ruleList[i].Key < ruleList[j].Key })
	writeJSON(w, 200, map[string]any{
		"notifications":        inbox,
		"device_notifications": device,
		"groups":               groups,
		"band_counts":          counts,
		"quiet_hours_active":   s.quietHoursActive(),
		"signal_rules":         ruleList,
		"band_precision":       bandPrecision(rules),
		"generated_at":         time.Now().Format(time.RFC3339),
	})
}

// signalFeedbackHTTP POST /api/v1/notifications/signal/feedback
// {kind,id,verdict: important|unimportant} or {reset:true}.
func (s *Server) signalFeedbackHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		Kind    string `json:"kind"`
		ID      int64  `json:"id"`
		Verdict string `json:"verdict"`
		Reset   bool   `json:"reset"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if body.Reset {
		if err := s.resetSignalRules(); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("signal_rules_reset", map[string]any{})
		writeJSON(w, 200, map[string]any{"ok": true, "reset": true})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	if kind == "" {
		kind = "notification"
	}
	if body.ID <= 0 {
		writeErr(w, 400, "bad_id", "id required")
		return
	}
	title, _, pkg, ok := s.loadNotif(kind, body.ID)
	_ = title
	if !ok {
		writeErr(w, 404, "not_found", "notification not found")
		return
	}
	var ruleKey string
	if kind == "device_notification" {
		ruleKey = "pkg:" + pkg
	} else {
		// inbox key by kind: look up the row's kind.
		ruleKey = "inbox:info"
		if ns, err := s.DB.ListNotifications(200, false); err == nil {
			for _, n := range ns {
				if n.ID == body.ID {
					k := n.Kind
					if k == "" {
						k = "info"
					}
					ruleKey = "inbox:" + k
					break
				}
			}
		}
	}
	important := strings.EqualFold(strings.TrimSpace(body.Verdict), "important")
	unimportant := strings.EqualFold(strings.TrimSpace(body.Verdict), "unimportant")
	if !important && !unimportant {
		writeErr(w, 400, "bad_verdict", "verdict must be important|unimportant")
		return
	}
	rule, err := s.saveSignalRule(ruleKey, important)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("signal_feedback", map[string]any{"kind": kind, "id": body.ID, "rule_key": ruleKey, "verdict": body.Verdict})
	writeJSON(w, 200, map[string]any{"ok": true, "rule": rule})
}
