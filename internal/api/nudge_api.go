package api

// Proactive memory nudges (v3.7): when something new arrives (device
// notification, inbox item, new fact), surface saved memory that
// mentions the same entity — with a plain reason and aggressive
// dedupe. Cheap lexical/entity matching only; Eco sentinel skips
// heavy work (FTS) and only allows entity-name overlap.

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"cognos/internal/store"
)

// nudgeTrigger describes what just arrived.
type nudgeTrigger struct {
	Kind  string // device_notification|notification|fact
	ID    int64
	Title string
	Text  string
}

// ecoSentinel reports whether heavy proactive work should be skipped.
func (s *Server) ecoSentinel() bool {
	if s.Eco == nil {
		return false
	}
	return s.Eco.Tick(context.Background()).State == "sentinel"
}

// matchingEntities extracts entity names mentioned in text (v3.8:
// word-boundary token-sequence match, case-insensitive).
func (s *Server) matchingEntities(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	ents, err := s.DB.ListEntities(500)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range ents {
		name := strings.TrimSpace(e.Name)
		if len([]rune(name)) < 3 {
			continue
		}
		if kind, _ := entityMention(text, name); kind == "exact" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// relationsForEntity returns facts mentioning the entity
// (v3.8: word-boundary match on subject/object separately).
func (s *Server) relationsForEntity(entity string, includeInactive bool) []store.Relation {
	rels, err := s.DB.ListRelations(500, includeInactive)
	if err != nil {
		return nil
	}
	out := []store.Relation{}
	for _, r := range rels {
		if k1, _ := entityMention(r.Subject, entity); k1 == "exact" {
			out = append(out, r)
			continue
		}
		if k2, _ := entityMention(r.Object, entity); k2 == "exact" {
			out = append(out, r)
		}
	}
	return out
}

// openTasksForEntity returns enabled jobs whose name/title mentions the entity.
func (s *Server) openTasksForEntity(entity string) []store.Job {
	jobs, err := s.DB.ListJobs()
	if err != nil {
		return nil
	}
	out := []store.Job{}
	for _, j := range jobs {
		if !j.Enabled {
			continue
		}
		if k, _ := entityMention(j.Name, entity); k == "exact" {
			out = append(out, j)
		}
	}
	return out
}

// recentNotifsForEntity returns recent inbox/device notifications mentioning the entity.
func (s *Server) recentNotifsForEntity(entity string) []map[string]any {
	out := []map[string]any{}
	if ns, err := s.DB.ListNotifications(50, false); err == nil {
		for _, n := range ns {
			if k, _ := entityMention(n.Title+" "+n.Body, entity); k == "exact" {
				out = append(out, map[string]any{"kind": "notification", "id": n.ID, "title": capText(n.Title, 120), "at": n.CreatedAt})
			}
		}
	}
	if ds, err := s.DB.ListDeviceNotifications(50); err == nil {
		for _, n := range ds {
			if k, _ := entityMention(n.Title+" "+n.Text, entity); k == "exact" {
				out = append(out, map[string]any{"kind": "device_notification", "id": n.ID, "title": capText(n.Title, 120), "at": n.PostedAt.Format(time.RFC3339)})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, _ := out[i]["at"].(string)
		aj, _ := out[j]["at"].(string)
		return ai > aj
	})
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

// quietWindowEnd returns the end of the current quiet window (the
// moment held nudges become digest-eligible). Zero when not in window.
func (qh QuietHours) windowEnd(from time.Time) time.Time {
	if !qh.Enabled {
		return time.Time{}
	}
	endMin, ok := parseHHMM(qh.End)
	if !ok {
		return time.Time{}
	}
	startMin, ok1 := parseHHMM(qh.Start)
	if !ok1 {
		return time.Time{}
	}
	cur := from.Hour()*60 + from.Minute()
	var end time.Time
	switch {
	case !qh.InWindow(from):
		return time.Time{}
	case startMin < endMin: // same-day window
		end = time.Date(from.Year(), from.Month(), from.Day(), endMin/60, endMin%60, 0, 0, from.Location())
	default: // overnight
		end = time.Date(from.Year(), from.Month(), from.Day(), endMin/60, endMin%60, 0, 0, from.Location())
		if cur >= startMin {
			end = end.Add(24 * time.Hour)
		}
	}
	if !end.After(from) {
		end = end.Add(24 * time.Hour)
	}
	return end
}

// ftsCandidates returns entity names whose trigger text has FTS hits
// but no word-boundary match (non-sentinel only). Weak by design.
func (s *Server) ftsCandidateEntities(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	ents, err := s.DB.ListEntities(500)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range ents {
		name := strings.TrimSpace(e.Name)
		if len([]rune(name)) < 3 || isGenericEntity(name) {
			continue
		}
		if kind, _ := entityMention(text, name); kind == "exact" {
			continue
		}
		// FTS over chunks for the entity name; a hit plus trigger-term
		// overlap marks a weak candidate.
		if hits, herr := s.DB.HybridSearch(name, store.SearchParams{Limit: 3}); herr == nil && len(hits) > 0 {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// maybeNudgeForTrigger is the single entry point (v3.8): word-boundary
// entity match → deterministic confidence → band → budget/quiet/
// feedback gates → stored nudge with evidence reason. Every
// suppression is counted; weak matches never surface automatically.
func (s *Server) maybeNudgeForTrigger(tr nudgeTrigger) {
	if s.DB.DeviceCapturePaused() {
		s.DB.BumpSuppression("paused")
		return
	}
	text := tr.Title + " " + tr.Text
	if strings.TrimSpace(text) == "" {
		return
	}
	sentinel := s.ecoSentinel()
	sens := s.loadNudgeSensitivity()
	dailyCap, winCap, winHours := s.loadNudgeBudget()
	now := time.Now()

	type cand struct {
		entity string
		kind   string // fts|exact
	}
	cands := []cand{}
	for _, e := range s.matchingEntities(text) {
		cands = append(cands, cand{entity: e, kind: "exact"})
	}
	if !sentinel {
		for _, e := range s.ftsCandidateEntities(text) {
			cands = append(cands, cand{entity: e, kind: "fts"})
		}
	} else if len(cands) == 0 && len(s.ftsCandidateEntities(text)) > 0 {
		s.DB.BumpSuppression("sentinel_fts")
	}
	// Sort candidates: exact first, then name (deterministic).
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].kind != cands[j].kind {
			return cands[i].kind == "exact"
		}
		return cands[i].entity < cands[j].entity
	})

	quiet := s.loadQuietHours()
	inQuiet := quiet.InWindow(now)
	quietEnd := quiet.windowEnd(now)

	for _, c := range cands {
		entity := c.entity
		entityKey := strings.ToLower(strings.TrimSpace(entity))
		titleKind, titleCount := entityMention(tr.Title, entity)
		bodyKind, bodyCount := entityMention(tr.Text, entity)
		mentions := titleCount + bodyCount
		if c.kind == "fts" {
			mentions = 1
		}
		rels := s.relationsForEntity(entity, false)
		tasks := s.openTasksForEntity(entity)

		// Match kind + evidence.
		matchKind := "body"
		var bestRel *store.Relation
		var bestTask *store.Job
		if len(tasks) > 0 {
			bestTask = &tasks[0]
			matchKind = "task_title"
		}
		for i := range rels {
			r := &rels[i]
			if k, _ := entityMention(r.Subject, entity); k == "exact" {
				bestRel = r
				if matchKind != "task_title" {
					matchKind = "relation_subject"
				}
				break
			}
		}
		if bestRel == nil {
			for i := range rels {
				r := &rels[i]
				if k, _ := entityMention(r.Object, entity); k == "exact" {
					bestRel = r
					if matchKind != "task_title" {
						matchKind = "relation_object"
					}
					break
				}
			}
		}
		if bestRel == nil && len(rels) > 0 {
			bestRel = &rels[0]
		}
		if matchKind == "body" {
			if c.kind == "fts" {
				matchKind = "fts"
			} else if titleKind == "exact" {
				matchKind = "title"
			} else if bodyKind == "exact" {
				matchKind = "body"
			}
		}
		if len(rels) == 0 && len(tasks) == 0 {
			if sentinel {
				continue
			}
			if c.kind == "exact" {
				continue // exact mention alone, no saved link: nothing to suggest
			}
			// fts-only with no link: weak, never auto-surface.
			s.DB.BumpSuppression("weak_match")
			continue
		}

		// Confidence inputs.
		relConf := 0.0
		if bestRel != nil {
			relConf = bestRel.Confidence
		}
		taskOverdue, taskFailing := false, false
		if bestTask != nil {
			if bestTask.LastStatus == "error" || bestTask.LastStatus == "failed" {
				taskFailing = true
			}
			if !bestTask.NextRunAt.IsZero() && bestTask.NextRunAt.Before(now) {
				taskOverdue = true
			}
		}
		isPerson := false
		if ents, err := s.DB.ListEntities(500); err == nil {
			for _, e := range ents {
				if strings.EqualFold(strings.TrimSpace(e.Name), entity) &&
					(strings.EqualFold(e.Kind, "person")) {
					isPerson = true
					break
				}
			}
		}
		conf := nudgeConfidence(nudgeMatchInput{
			MatchKind: matchKind, Mentions: mentions, RelationConf: relConf,
			HasTask: bestTask != nil, TaskOverdue: taskOverdue, TaskFailing: taskFailing,
			EntityIsPerson: isPerson, Generic: isGenericEntity(entity),
		})
		band := bandForConfidence(conf, sens)
		if band == "weak" {
			s.DB.BumpSuppression("weak_match")
			continue
		}
		// Strong + overdue/failing ⇒ now. Otherwise strong ⇒ break.
		if band == "break" && (taskOverdue || taskFailing) {
			band = "now"
		}

		// Topic.
		topic := "fact"
		var factID, taskID int64
		if bestTask != nil {
			taskID = bestTask.ID
			topic = "task"
		}
		if bestRel != nil {
			factID = bestRel.ID
			if topic == "fact" {
				topic = strings.ToLower(strings.TrimSpace(bestRel.Predicate))
				if topic == "" {
					topic = "fact"
				}
			}
		}
		topicKey := strings.ToLower(strings.TrimSpace(topic))
		pairKey := feedbackKey(entityKey, topicKey)

		// Feedback gates (Stage 3 learning).
		if s.nudgeEntitySnoozed(entityKey, now) {
			s.DB.BumpSuppression("snoozed_entity")
			continue
		}
		fb := s.nudgeFeedbackFor(pairKey, entityKey)
		if fb.NotRelevant >= 2 && band == "digest" {
			s.DB.BumpSuppression("feedback_demoted")
			continue
		}
		if fb.NotRelevant >= 2 && band == "break" {
			band = "digest"
		}
		if fb.Dismissed+fb.NotRelevant >= 3 && !fb.LastActionAt.IsZero() &&
			now.Sub(fb.LastActionAt) < 7*24*time.Hour {
			s.DB.BumpSuppression("feedback_demoted")
			continue
		}
		if fb.Opened >= 2 && band == "digest" {
			band = "break" // promote, never to now on feedback alone
		}

		// Reason with evidence.
		evidence := []string{}
		if titleKind == "exact" {
			evidence = append(evidence, entity+" mentioned in title")
		} else if bodyKind == "exact" {
			evidence = append(evidence, entity+" mentioned in body")
		} else if c.kind == "fts" {
			evidence = append(evidence, "related memory mentions "+entity)
		}
		if bestTask != nil {
			evidence = append(evidence, fmt.Sprintf("open task “%s”", capText(bestTask.Name, 80)))
		}
		if bestRel != nil {
			evidence = append(evidence, "fact: "+capText(bestRel.Subject+" "+bestRel.Predicate+" "+bestRel.Object, 120))
		}
		evidence = append(evidence, matchKind+" match · conf "+itoaMin3(conf))
		reason := strings.Join(evidence, " · ")
		title := fmt.Sprintf("Related to %s", entity)
		body := capText(tr.Title, 120)
		if body == "" {
			body = capText(tr.Text, 160)
		}
		dedupe := fmt.Sprintf("%s|%s|%s", entityKey, topicKey, now.Format("2006-01-02"))

		// Quiet holding: store held, released at window end.
		deliverBand := band
		var deliverAfter time.Time
		if inQuiet {
			deliverBand = "quiet"
			deliverAfter = quietEnd
		}

		// Budget (exempt: now-band overdue/failing; still window-capped).
		exempt := deliverBand == "now" && (taskOverdue || taskFailing)
		if !exempt {
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			if dailyCap >= 0 && s.DB.CountLiveNudgesCreatedSince(dayStart) >= dailyCap {
				s.DB.BumpSuppression("budget_daily")
				continue
			}
		}
		if winCap >= 0 && winHours > 0 {
			latest := s.DB.LatestLiveNudgeCreatedAt()
			if !latest.IsZero() && now.Sub(latest) < time.Duration(winHours)*time.Hour {
				// Count live nudges inside the rolling window.
				sinceW := now.Add(-time.Duration(winHours) * time.Hour)
				if s.DB.CountLiveNudgesCreatedSince(sinceW) >= winCap {
					s.DB.BumpSuppression("budget_window")
					continue
				}
			}
		}

		n := store.MemoryNudge{
			EntityKey: entityKey, TopicKey: topicKey, DedupeKey: dedupe,
			Title: title, Body: body, Reason: reason, Band: deliverBand,
			MatchKind: matchKind, Confidence: conf, DeliverAfter: deliverAfter,
			TriggerKind: tr.Kind, TriggerID: tr.ID, FactID: factID, TaskID: taskID,
			CreatedAt: now, ExpiresAt: now.Add(48 * time.Hour),
		}
		// Quiet-held items must survive until release: extend expiry.
		if inQuiet && !deliverAfter.IsZero() && deliverAfter.Add(48*time.Hour).After(n.ExpiresAt) {
			n.ExpiresAt = deliverAfter.Add(48 * time.Hour)
		}
		if id, created, err := s.DB.AddMemoryNudge(n); err == nil && created {
			s.audit("memory_nudge_created", map[string]any{
				"id": id, "entity": entityKey, "topic": topicKey, "trigger": tr.Kind,
				"band": deliverBand, "match_kind": matchKind, "confidence": conf,
			})
		} else if err == nil && !created {
			s.DB.BumpSuppression("deduped")
		}
	}
}

func itoaMin3(n int) string { return itoaMin(n) }

// contextBrief GET /api/v1/memory/context?q=<entity or free text>
// Deterministic panel: facts, open tasks, recent related notifications.
func (s *Server) contextBrief(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, 400, "missing_q", "query ?q= required")
		return
	}
	// If q itself is an entity name, brief it directly; else find entities in q.
	entities := s.matchingEntities(q)
	if len(entities) == 0 {
		entities = []string{q}
	}
	entity := entities[0]
	rels := s.relationsForEntity(entity, false)
	facts := []map[string]any{}
	for _, rel := range rels {
		if len(facts) >= 10 {
			break
		}
		facts = append(facts, map[string]any{
			"id": rel.ID, "subject": rel.Subject, "predicate": rel.Predicate, "object": rel.Object,
			"confidence": rel.Confidence, "pinned": rel.Pinned, "created_at": rel.CreatedAt,
		})
	}
	tasks := []map[string]any{}
	for _, j := range s.openTasksForEntity(entity) {
		if len(tasks) >= 10 {
			break
		}
		tasks = append(tasks, map[string]any{"id": j.ID, "name": j.Name, "next_run_at": j.NextRunAt.Format(time.RFC3339), "enabled": j.Enabled})
	}
	notifs := s.recentNotifsForEntity(entity)
	// v3.9: supersession receipts for this entity (capped, labelled).
	updates := []map[string]any{}
	if ups, err := s.DB.KnowledgeUpdatesForEntity(entity, 5); err == nil {
		for _, u := range ups {
			updates = append(updates, map[string]any{
				"predicate": u.Predicate, "old_object": u.OldObject, "new_object": u.NewObject,
				"old_id": u.OldID, "new_id": u.NewID, "at": u.At,
			})
		}
	}
	writeJSON(w, 200, map[string]any{
		"entity": entity, "facts": facts, "tasks": tasks, "notifications": notifs,
		"knowledge_updates": updates,
		"counts":            map[string]int{"facts": len(facts), "tasks": len(tasks), "notifications": len(notifs), "knowledge_updates": len(updates)},
	})
}

// nudgesHTTP GET /api/v1/memory/nudges?include_dismissed=1
func (s *Server) nudgesHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	include := r.URL.Query().Get("include_dismissed") == "1"
	rows, err := s.DB.ListMemoryNudges(20, include)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"nudges": rows, "count": len(rows)})
}

// nudgeDismissHTTP POST /api/v1/memory/nudges/dismiss
// {id} | {id, opened:true} | {id, verdict:"not_relevant"} |
// {id, snooze_days:1|7|0} | {entity, snooze_days} (entity-level snooze).
func (s *Server) nudgeDismissHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		ID         int64  `json:"id,omitempty"`
		Opened     bool   `json:"opened,omitempty"`
		Verdict    string `json:"verdict,omitempty"`
		SnoozeDays *int   `json:"snooze_days,omitempty"`
		Entity     string `json:"entity,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	now := time.Now()

	// Entity-level snooze without a nudge id.
	if body.SnoozeDays != nil && strings.TrimSpace(body.Entity) != "" && body.ID <= 0 {
		m, _ := s.DB.NudgeFeedbackMap()
		k := entitySnoozeKey(body.Entity)
		fb := m[k]
		days := *body.SnoozeDays
		until := now.Add(time.Duration(days) * 24 * time.Hour)
		if days == 0 {
			until = now.Add(100 * 365 * 24 * time.Hour)
		}
		fb.SnoozeUntil = until
		fb.LastActionAt = now
		m[k] = fb
		if err := s.DB.SaveNudgeFeedback(m); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("nudge_snoozed", map[string]any{"entity": strings.ToLower(strings.TrimSpace(body.Entity)), "days": days})
		writeJSON(w, 200, map[string]any{"ok": true, "settings": s.nudgeSettingsState()})
		return
	}

	if body.ID <= 0 {
		writeErr(w, 400, "bad_id", "id required")
		return
	}
	rows, err := s.DB.ListMemoryNudgesSince(now.Add(-30*24*time.Hour), 5000, true)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	var target *store.MemoryNudge
	for i := range rows {
		if rows[i].ID == body.ID {
			target = &rows[i]
			break
		}
	}
	if target == nil {
		writeErr(w, 404, "not_found", "nudge not found")
		return
	}

	verdict := ""
	switch {
	case body.Opened:
		verdict = "opened"
		if err := s.DB.OpenMemoryNudge(body.ID); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
	case strings.EqualFold(strings.TrimSpace(body.Verdict), "not_relevant"):
		verdict = "not_relevant"
		if err := s.DB.DismissMemoryNudge(body.ID); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
	default:
		verdict = "dismissed"
		if err := s.DB.DismissMemoryNudge(body.ID); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
	}
	_ = s.DB.SetNudgeVerdict(body.ID, verdict)

	// Learn: pair counts + optional entity snooze.
	m, _ := s.DB.NudgeFeedbackMap()
	pk := feedbackKey(target.EntityKey, target.TopicKey)
	fb := m[pk]
	fb.LastActionAt = now
	switch verdict {
	case "opened":
		fb.Opened++
	case "not_relevant":
		fb.NotRelevant++
	default:
		fb.Dismissed++
	}
	m[pk] = fb
	if body.SnoozeDays != nil {
		days := *body.SnoozeDays
		until := now.Add(time.Duration(days) * 24 * time.Hour)
		if days == 0 {
			until = now.Add(100 * 365 * 24 * time.Hour)
		}
		sk := entitySnoozeKey(target.EntityKey)
		sfb := m[sk]
		sfb.SnoozeUntil = until
		sfb.LastActionAt = now
		m[sk] = sfb
	}
	if err := s.DB.SaveNudgeFeedback(m); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("memory_nudge_action", map[string]any{
		"id": body.ID, "verdict": verdict,
		"snooze_days": body.SnoozeDays != nil,
	})
	writeJSON(w, 200, map[string]any{"ok": true, "verdict": verdict, "settings": s.nudgeSettingsState()})
}
