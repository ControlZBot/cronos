// Today digest (v3.5): one aggregation of what matters now, built from
// existing honest sources. Each section degrades independently - a down
// bridge reports unavailable (never an empty-as-free calendar).
package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cognos/internal/agent"
)

type todaySuggestion struct {
	Text   string `json:"text"`
	Deck   string `json:"deck,omitempty"`
	Action string `json:"action,omitempty"`
}

func capText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// today builds the digest. ctx bounds the bridge calendar probe.
func (s *Server) today(ctx context.Context) map[string]any {
	now := time.Now()
	out := map[string]any{"generated_at": now.Format(time.RFC3339)}

	// --- now / eco ---
	nowSec := map[string]any{"clock": now.Format("Mon 2 Jan 15:04")}
	{
		qh := s.loadQuietHours()
		nowSec["quiet_hours_active"] = qh.InWindow(now)
		nowSec["quiet_hours"] = map[string]any{"enabled": qh.Enabled, "start": qh.Start, "end": qh.End}
	}
	if s.Eco != nil {
		st := s.Eco.Tick(ctx)
		nowSec["eco_state"] = st.State
		nowSec["eco_mode"] = st.Mode
		nowSec["eco_reasons"] = st.Reasons
		nowSec["deferred_jobs"] = st.DeferredJobs
		nowSec["pending_episodes"] = st.PendingEpisodes
		nowSec["pending_charging_tasks"] = st.PendingCharging
	}
	out["now"] = nowSec

	// --- calendar via bridge ---
	calCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	calOut, calErr := s.callBridge(calCtx, "calendar.list", map[string]any{"days": 2})
	cancel()
	if calErr != nil {
		out["calendar"] = map[string]any{"status": "unavailable", "reason": "Android bridge unreachable - calendar unknown, not empty"}
	} else {
		events, _ := calOut["events"].([]any)
		shown := []any{}
		for i, e := range events {
			if i >= 5 {
				break
			}
			shown = append(shown, e)
		}
		out["calendar"] = map[string]any{"status": "ok", "events": shown, "count": len(events)}
	}

	// --- inbox (cognos) ---
	unread, _ := s.DB.UnreadNotificationCount()
	recent, _ := s.DB.ListNotifications(5, false)
	inboxItems := []map[string]any{}
	for _, n := range recent {
		inboxItems = append(inboxItems, map[string]any{"id": n.ID, "title": capText(n.Title, 120), "kind": n.Kind, "read": n.Read, "created_at": n.CreatedAt})
	}
	out["inbox"] = map[string]any{"unread": unread, "recent": inboxItems}

	// --- device notifications ---
	devs, _ := s.DB.ListDeviceNotifications(5)
	devItems := []map[string]any{}
	for _, n := range devs {
		devItems = append(devItems, map[string]any{"id": n.ID, "pkg": n.Pkg, "title": capText(n.Title, 120), "text": capText(n.Text, 160), "posted_at": n.PostedAt.Format(time.RFC3339)})
	}
	out["device_notifications"] = map[string]any{"recent": devItems, "count_shown": len(devItems)}

	// --- jobs / automations ---
	jobRows, _ := s.DB.ListJobs()
	failed := []string{}
	dueSoon := []map[string]any{}
	for _, j := range jobRows {
		if j.LastStatus == "error" || j.LastStatus == "failed" {
			failed = append(failed, j.Name)
		}
		if j.Enabled && !j.NextRunAt.IsZero() && j.NextRunAt.After(now) && j.NextRunAt.Before(now.Add(24*time.Hour)) {
			dueSoon = append(dueSoon, map[string]any{"name": j.Name, "next_run_at": j.NextRunAt.Format(time.RFC3339)})
		}
	}
	autos, _ := s.DB.ListAutomations()
	autoFailed := 0
	for _, a := range autos {
		if a.Enabled && (a.LastStatus == "error" || a.LastStatus == "failed") {
			autoFailed++
		}
	}
	out["jobs"] = map[string]any{"failed": failed, "due_soon": dueSoon, "automations_failing": autoFailed, "total": len(jobRows)}

	// --- memory ---
	total, chunked, _ := s.DB.EpisodeBackfillStats()
	tags, _ := s.DB.EmbeddingTagStats()
	embedded := 0
	for _, n := range tags {
		embedded += n
	}
	rels, _ := s.DB.ListRelations(5, false)
	// v3.9 knowledge-update lines: extractive supersession receipts.
	updates := []map[string]any{}
	if ups, err := s.DB.RecentKnowledgeUpdates(5); err == nil {
		for _, u := range ups {
			updates = append(updates, map[string]any{
				"subject": u.Subject, "predicate": u.Predicate,
				"old_object": u.OldObject, "new_object": u.NewObject,
				"old_id": u.OldID, "new_id": u.NewID, "at": u.At,
				"text": fmt.Sprintf("%s · %s updated: %s → %s (fact #%d→#%d)", u.Subject, u.Predicate, u.OldObject, u.NewObject, u.OldID, u.NewID),
			})
		}
	}
	out["memory"] = map[string]any{
		"episodes_total": total, "episodes_indexed": chunked,
		"coverage_pct": pctOf(chunked, total), "embedded_chunks": embedded,
		"active_tag": s.activeEmbeddingTag(), "newest_facts": len(rels),
		"knowledge_updates": updates,
	}

	// --- readiness worst ---
	itemsAny, _ := s.readiness()["items"].([]readinessItem)
	worst := "ok"
	worstID := ""
	rank := map[string]int{"ok": 0, "not_configured": 1, "unknown": 2, "degraded": 3}
	for _, it := range itemsAny {
		if rank[it.Status] > rank[worst] {
			worst = it.Status
			worstID = it.ID
		}
	}
	out["readiness"] = map[string]any{"worst": worst, "worst_item": worstID}

	// --- signal (v3.7): top priority items + digest counts ---
	// --- v3.8: grouped later/quiet visibility ("what's being batched") ---
	{
		inboxAll, deviceAll, groups, counts := s.signalPayload("")
		top := []map[string]any{}
		appendTop := func(list []map[string]any, kind string) {
			n := 0
			for _, it := range list {
				if n >= 3 {
					break
				}
				if it["priority_band"] == "now" || it["priority_band"] == "soon" {
					m := map[string]any{}
					for _, k := range []string{"id", "title", "pkg", "priority_score", "priority_band", "priority_reasons"} {
						m[k] = it[k]
					}
					m["kind"] = kind
					top = append(top, m)
					n++
				}
			}
		}
		appendTop(inboxAll, "notification")
		appendTop(deviceAll, "device_notification")
		out["signal"] = map[string]any{
			"top": top, "band_counts": counts, "groups": groups,
			"quiet_hours_active": s.quietHoursActive(),
			"digest_note":        "later/quiet items batch into Today, wake briefs, and the morning brief",
		}
	}

	// --- proactive nudges (v3.7 stored; v3.8 effective bands + stats) ---
	{
		nowT := time.Now()
		rows, _ := s.DB.ListMemoryNudges(10, false)
		quietHeld := 0
		items := []map[string]any{}
		for _, n := range rows {
			effBand := effectiveNudgeBand(n, nowT)
			if effBand == "quiet" {
				quietHeld++
				continue // held items stay hidden until release
			}
			items = append(items, map[string]any{
				"id": n.ID, "title": n.Title, "body": capText(n.Body, 160),
				"reason": n.Reason, "band": effBand, "stored_band": n.Band,
				"entity": n.EntityKey, "topic": n.TopicKey,
				"match_kind": n.MatchKind, "confidence": n.Confidence,
				"fact_id": n.FactID, "task_id": n.TaskID,
				"created_at": n.CreatedAt.Format(time.RFC3339),
			})
			if len(items) >= 5 {
				break
			}
		}
		// Compact 28d quality line (same math as /nudges/stats).
		statsRows, _ := s.DB.ListMemoryNudgesSince(nowT.Add(-28*24*time.Hour), 5000, true)
		created, opened, judged := 0, 0, 0
		for _, n := range statsRows {
			created++
			switch {
			case n.Verdict == "not_relevant":
				judged++
			case n.Opened || n.Verdict == "opened":
				opened++
				judged++
			case n.Dismissed || n.Verdict == "dismissed":
				judged++
			}
		}
		acceptance := 0.0
		if judged > 0 {
			acceptance = 100 * float64(opened) / float64(judged)
		}
		out["nudges"] = map[string]any{
			"items": items, "count": len(items),
			"quiet_held": quietHeld,
			"stats_28d": map[string]any{
				"created": created, "opened": opened, "judged": judged,
				"acceptance_rate": acceptance,
			},
			"controls": s.nudgeSettingsState(),
		}
	}

	// --- away (v3.6) ---
	away := s.awaySection()
	out["away"] = away

	// --- clock skew (v3.6, best-effort ping probe) ---
	skewMs := int64(0)
	skewKnown := false
	{
		ctx2, cancel2 := context.WithTimeout(ctx, 2*time.Second)
		if ping, perr := s.callBridge(ctx2, "ping", map[string]any{}); perr == nil {
			skewMs, skewKnown = clockSkewFromPing(ping, time.Now().UnixMilli())
		}
		cancel2()
	}
	out["clock_skew_s"] = skewMs
	out["clock_skew_known"] = skewKnown

	// --- suggestions (deterministic, from the same fields) ---
	sug := []todaySuggestion{}
	sig, fresh := s.deviceSample()
	if !sig.UpdatedAt.IsZero() && !fresh {
		sug = append(sug, todaySuggestion{Text: "Device signals are stale - Eco may be guessing less than usual.", Deck: "vault", Action: "open_android"})
	}
	if nowSec["eco_state"] == agent.EcoSentinel {
		sug = append(sug, todaySuggestion{Text: "Brain is quiet; heavy work is deferred. Plug in or run catch-up.", Deck: "vault", Action: "catch_up"})
	}
	if unread > 0 {
		sug = append(sug, todaySuggestion{Text: fmt.Sprintf("%d unread inbox notification(s).", unread), Deck: "auto"})
	}
	if len(devItems) > 0 {
		sug = append(sug, todaySuggestion{Text: "New device notifications captured - tap to triage.", Deck: "auto"})
	}
	if len(failed) > 0 {
		sug = append(sug, todaySuggestion{Text: "Failing job(s): " + strings.Join(failed, ", "), Deck: "vault"})
	}
	if total > chunked {
		sug = append(sug, todaySuggestion{Text: "Some conversations are not indexed yet - backfill finishes cross-chat recall.", Deck: "memory", Action: "backfill"})
	}
	if worst == "degraded" || worst == "unknown" {
		sug = append(sug, todaySuggestion{Text: "Setup needs attention: " + worstID + " (", Deck: "vault", Action: "readiness"})
		sug[len(sug)-1].Text = "Setup needs attention: " + worstID
	}
	if away["status"] == "ok" {
		dn, _ := away["device_notifications"].(map[string]any)
		devN, _ := dn["count"].(int)
		fj, _ := away["failed_jobs"].(int)
		if devN > 0 || fj > 0 {
			sug = append(sug, todaySuggestion{Text: fmt.Sprintf("While you were away (%v): %d notification(s), %d failing job(s).", away["away_text"], devN, fj), Deck: "auto"})
		}
	}
	out["suggestions"] = sug
	return out
}

// weeklyReviewText composes the v3.9 Sunday review from existing stats
// only (no new capture): nudge acceptance (28d), signal precision, decay
// events (7d), quiet-held released, failing jobs.
func (s *Server) weeklyReviewText() string {
	now := time.Now()
	var b strings.Builder
	b.WriteString("🗓 cognos weekly review — " + now.Format("Mon 2 Jan 15:04") + "\n")
	rows, _ := s.DB.ListMemoryNudgesSince(now.Add(-28*24*time.Hour), 5000, true)
	created, opened, judged := 0, 0, 0
	for _, n := range rows {
		created++
		switch {
		case n.Verdict == "not_relevant":
			judged++
		case n.Opened || n.Verdict == "opened":
			opened++
			judged++
		case n.Dismissed || n.Verdict == "dismissed":
			judged++
		}
	}
	acc := 0.0
	if judged > 0 {
		acc = 100 * float64(opened) / float64(judged)
	}
	fmt.Fprintf(&b, "- Nudges (28d): %d created, %d judged, acceptance %.0f%%\n", created, judged, acc)
	prec := bandPrecision(s.signalRules())
	fmt.Fprintf(&b, "- Signal verdicts: %v important / %v unimportant (precision %.2f)\n", prec["important"], prec["unimportant"], prec["precision"])
	var decayed int
	_ = s.DB.SQL().QueryRow(`SELECT COUNT(*) FROM memory_events WHERE event_type='decayed' AND created_at>=?`, now.Add(-7*24*time.Hour).Format("2006-01-02T15:04:05Z")).Scan(&decayed)
	fmt.Fprintf(&b, "- Decay events (7d): %d\n", decayed)
	held := 0
	if nrows, err := s.DB.ListMemoryNudges(200, false); err == nil {
		for _, n := range nrows {
			if effectiveNudgeBand(n, now) == "quiet" {
				held++
			}
		}
	}
	fmt.Fprintf(&b, "- Quiet-held nudges awaiting release: %d\n", held)
	if jobs, err := s.DB.ListJobs(); err == nil {
		failed := 0
		for _, j := range jobs {
			if j.LastStatus == "error" || j.LastStatus == "failed" {
				failed++
			}
		}
		fmt.Fprintf(&b, "- Failing jobs: %d\n", failed)
	}
	return b.String()
}

func (s *Server) todayHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	writeJSON(w, 200, s.today(r.Context()))
}

// todayBriefText renders the digest as compact chat text for today_brief.
func (s *Server) todayBriefText() string {
	d := s.today(context.Background())
	var b strings.Builder
	nowSec, _ := d["now"].(map[string]any)
	fmt.Fprintf(&b, "Today - %v (eco %v)", nowSec["clock"], nowSec["eco_state"])
	if cal, ok := d["calendar"].(map[string]any); ok {
		if cal["status"] == "ok" {
			fmt.Fprintf(&b, "\nCalendar: %v upcoming event(s) in the next 2 days.", cal["count"])
		} else {
			b.WriteString("\nCalendar: unavailable (Android bridge unreachable - unknown, not free).")
		}
	}
	if inbox, ok := d["inbox"].(map[string]any); ok {
		fmt.Fprintf(&b, "\nInbox: %v unread.", inbox["unread"])
	}
	if sig, ok := d["signal"].(map[string]any); ok {
		if counts, ok := sig["band_counts"].(map[string]int); ok && counts["now"] > 0 {
			fmt.Fprintf(&b, "\nSignal: %d item(s) need attention now.", counts["now"])
		}
		if top, ok := sig["top"].([]map[string]any); ok {
			for _, it := range top {
				title, _ := it["title"].(string)
				band, _ := it["priority_band"].(string)
				fmt.Fprintf(&b, "\n- [%s] %s", band, capText(title, 100))
			}
		}
	}
	if nud, ok := d["nudges"].(map[string]any); ok {
		if items, ok := nud["items"].([]map[string]any); ok && len(items) > 0 {
			b.WriteString("\nRelated nudges:")
			for _, it := range items {
				title, _ := it["title"].(string)
				reason, _ := it["reason"].(string)
				fmt.Fprintf(&b, "\n- %s — %s", capText(title, 80), capText(reason, 160))
			}
		}
		if qh, _ := nud["quiet_held"].(int); qh > 0 {
			fmt.Fprintf(&b, "\n(%d nudge(s) held by quiet hours; released into digests after.)", qh)
		}
	}
	if dev, ok := d["device_notifications"].(map[string]any); ok {
		fmt.Fprintf(&b, " Device notifications shown: %v.", dev["count_shown"])
	}
	if jobs, ok := d["jobs"].(map[string]any); ok {
		if f, _ := jobs["failed"].([]string); len(f) > 0 {
			fmt.Fprintf(&b, "\nFailing jobs: %s", strings.Join(f, ", "))
		}
	}
	if away, ok := d["away"].(map[string]any); ok && away["status"] == "ok" {
		fmt.Fprintf(&b, "\nAway %v.", away["away_text"])
	}
	if known, _ := d["clock_skew_known"].(bool); known {
		sk, _ := d["clock_skew_s"].(int64)
		if sk > 300 || sk < -300 {
			fmt.Fprintf(&b, "\nPhone clock differs by ~%s - notification times may look off.", formatClockSkew(sk))
		}
	}
	if mem, ok := d["memory"].(map[string]any); ok {
		fmt.Fprintf(&b, "\nMemory: %v/%v episodes indexed.", mem["episodes_indexed"], mem["episodes_total"])
		if ups, ok := mem["knowledge_updates"].([]map[string]any); ok && len(ups) > 0 {
			b.WriteString("\nChanged facts:")
			for _, u := range ups {
				if tx, _ := u["text"].(string); tx != "" {
					fmt.Fprintf(&b, "\n- %s", capText(tx, 160))
				}
			}
		}
	}
	if sug, ok := d["suggestions"].([]todaySuggestion); ok && len(sug) > 0 {
		b.WriteString("\nSuggestions:")
		for _, sg := range sug {
			fmt.Fprintf(&b, "\n- %s", sg.Text)
		}
	}
	return b.String()
}
