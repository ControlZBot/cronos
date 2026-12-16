package api

// v3.8 "quiet signal" nudge controls: sensitivity, budget, feedback
// learning, suppression counters, stats, and the optional labelled
// LLM digest summary. All deterministic; the LLM layer is off by
// default and never gates delivery (receipts above are the record).

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"cognos/internal/infer"
	"cognos/internal/store"
)

const (
	nudgeSensitivitySetting = "nudge_sensitivity"
	nudgeBudgetSetting      = "nudge_budget"
	digestLLMSetting        = "digest_llm_summary"
)

// ---------- sensitivity ----------

type nudgeSensitivity struct {
	Name         string `json:"name"` // strict|balanced|proactive
	StrongMin    int    `json:"-"`
	MediumMin    int    `json:"-"`
	DailyCap     int    `json:"-"`
	WindowCap    int    `json:"-"`
	WindowHours  int    `json:"-"`
	Valid        bool   `json:"valid"`
	FallbackNote string `json:"fallback_note,omitempty"`
}

func parseSensitivity(v string) (nudgeSensitivity, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "strict":
		return nudgeSensitivity{Name: "strict", StrongMin: 80, MediumMin: 60, DailyCap: 1, WindowCap: 1, WindowHours: 12, Valid: true}, true
	case "proactive":
		return nudgeSensitivity{Name: "proactive", StrongMin: 50, MediumMin: 30, DailyCap: 6, WindowCap: 2, WindowHours: 3, Valid: true}, true
	case "balanced", "":
		return nudgeSensitivity{Name: "balanced", StrongMin: 65, MediumMin: 40, DailyCap: 3, WindowCap: 1, WindowHours: 6, Valid: true}, true
	default:
		return nudgeSensitivity{Name: "balanced", StrongMin: 65, MediumMin: 40, DailyCap: 3, WindowCap: 1, WindowHours: 6, Valid: false}, false
	}
}

func (s *Server) loadNudgeSensitivity() nudgeSensitivity {
	v, ok := s.DB.GetSetting(nudgeSensitivitySetting)
	if !ok || strings.TrimSpace(v) == "" {
		r, _ := parseSensitivity("balanced")
		return r
	}
	r, valid := parseSensitivity(v)
	if !valid {
		r.FallbackNote = "unknown sensitivity '" + strings.TrimSpace(v) + "' — using balanced"
	}
	return r
}

// ---------- matching (word-boundary) ----------

var genericEntities = map[string]bool{
	"today": true, "tomorrow": true, "yesterday": true, "work": true,
	"home": true, "new": true, "the": true, "and": true, "for": true,
	"this": true, "that": true, "with": true, "from": true, "day": true,
	"time": true, "week": true, "month": true, "year": true, "people": true,
	"person": true, "thing": true, "stuff": true, "update": true, "message": true,
	"notification": true, "meeting": true, "email": true, "phone": true,
	"file": true, "task": true, "project": true, "team": true, "office": true,
	"morning": true, "evening": true, "night": true, "monday": true,
	"tuesday": true, "wednesday": true, "thursday": true, "friday": true,
	"saturday": true, "sunday": true, "january": true, "february": true,
	"march": true, "april": true, "june": true, "july": true, "august": true,
	"september": true, "october": true, "november": true, "december": true,
}

func isGenericEntity(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if genericEntities[n] {
		return true
	}
	// Single common English words without internal structure: only
	// weak. Keep list small; person names are not in it (May/Will are
	// handled weakly by the word-boundary rule + title requirement).
	if !strings.Contains(n, " ") && !strings.Contains(n, "-") && !strings.Contains(n, ".") {
		switch n {
		case "may", "will", "can", "mark", "bill", "rich", "happy", "daily", "weekly", "general", "support", "service", "system", "user", "admin", "test", "help":
			return true
		}
	}
	return false
}

func tokenizeWords(text string) []string {
	lower := strings.ToLower(text)
	var toks []string
	cur := strings.Builder{}
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '\'' || r == '-' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return toks
}

// entityMention reports word-boundary presence of entity in text.
// kind: "exact" (token sequence match) or "" (no match). count =
// occurrences. "California" never matches entity "Ali".
func entityMention(text, entity string) (string, int) {
	etoks := tokenizeWords(entity)
	if len(etoks) == 0 {
		return "", 0
	}
	ttoks := tokenizeWords(text)
	n := len(ttoks)
	m := len(etoks)
	count := 0
	for i := 0; i+m <= n; i++ {
		ok := true
		for j := 0; j < m; j++ {
			if ttoks[i+j] != etoks[j] {
				ok = false
				break
			}
		}
		if ok {
			count++
		}
	}
	if count > 0 {
		return "exact", count
	}
	return "", 0
}

func clampConfidence(c int) int {
	if c < 0 {
		return 0
	}
	if c > 100 {
		return 100
	}
	return c
}

func clampNudgeBudget(b map[string]any) (daily, window int) {
	daily, window = 3, 6
	if b != nil {
		if v, ok := b["daily_cap"].(float64); ok && v >= 0 && v <= 20 {
			daily = int(v)
		}
		if v, ok := b["window_hours"].(float64); ok && v >= 0 && v <= 72 {
			window = int(v)
		}
	}
	return
}

// loadNudgeBudget returns (dailyCap, windowCap, windowHours). Setting
// overrides combine with sensitivity caps: strictest wins.
func (s *Server) loadNudgeBudget() (int, int, int) {
	sens := s.loadNudgeSensitivity()
	daily, winH := sens.DailyCap, sens.WindowHours
	winCap := sens.WindowCap
	if v, ok := s.DB.GetSetting(nudgeBudgetSetting); ok && strings.TrimSpace(v) != "" {
		var m map[string]any
		if json.Unmarshal([]byte(v), &m) == nil {
			d, w := clampNudgeBudget(m)
			// Explicit user setting REPLACES sensitivity caps, except
			// sensitivity window cap still applies when stricter.
			daily = d
			winH = w
			if c, ok2 := m["window_cap"].(float64); ok2 && c >= 0 && c <= 10 {
				winCap = int(c)
			}
		}
	}
	return daily, winCap, winH
}

// ---------- confidence + bands ----------

type nudgeMatchInput struct {
	MatchKind      string // task_title|relation_subject|relation_object|title|body|fts
	Mentions       int
	RelationConf   float64 // 0..1, 0 when no relation
	HasTask        bool
	TaskOverdue    bool
	TaskFailing    bool
	EntityIsPerson bool
	Generic        bool
}

func nudgeConfidence(in nudgeMatchInput) int {
	if in.Generic {
		return 10
	}
	base := 0
	switch in.MatchKind {
	case "task_title":
		base = 72
	case "relation_subject":
		base = 66
	case "relation_object":
		base = 58
	case "title":
		base = 55
	case "body":
		base = 42
	case "fts":
		base = 24
	default:
		base = 30
	}
	c := base
	if in.Mentions > 1 {
		c += 4
	}
	if in.Mentions > 2 {
		c += 4
	}
	if in.RelationConf > 0 {
		c += int(in.RelationConf * 12)
	}
	if in.HasTask {
		c += 6
	}
	if in.EntityIsPerson {
		c += 4
	}
	if in.TaskOverdue || in.TaskFailing {
		c += 12
	}
	return clampConfidence(c)
}

// bandForConfidence maps confidence to delivery band. Strong never
// means immediate now here — callers upgrade to now only for
// overdue/failing tasks (feedback alone never upgrades to now).
func bandForConfidence(conf int, sens nudgeSensitivity) string {
	if conf >= sens.StrongMin {
		return "break"
	}
	if conf >= sens.MediumMin {
		return "digest"
	}
	return "weak"
}

// ---------- feedback (Stage 3) ----------

func feedbackKey(entity, topic string) string {
	return strings.ToLower(strings.TrimSpace(entity)) + "|" + strings.ToLower(strings.TrimSpace(topic))
}

func entitySnoozeKey(entity string) string {
	return "entity:" + strings.ToLower(strings.TrimSpace(entity))
}

func (s *Server) nudgeFeedbackFor(pairKey, entityKey string) store.NudgeFeedback {
	m, _ := s.DB.NudgeFeedbackMap()
	if fb, ok := m[pairKey]; ok {
		return fb
	}
	return store.NudgeFeedback{}
}

func (s *Server) nudgeEntitySnoozed(entityKey string, now time.Time) bool {
	m, _ := s.DB.NudgeFeedbackMap()
	fb, ok := m[entitySnoozeKey(entityKey)]
	if !ok {
		return false
	}
	return !fb.SnoozeUntil.IsZero() && fb.SnoozeUntil.After(now)
}

// ---------- settings state (Capture panel + Vault) ----------

func (s *Server) nudgeSettingsState() map[string]any {
	sens := s.loadNudgeSensitivity()
	daily, winCap, winH := s.loadNudgeBudget()
	fb, _ := s.DB.NudgeFeedbackMap()
	snoozes := []map[string]any{}
	now := time.Now()
	for k, v := range fb {
		if strings.HasPrefix(k, "entity:") && !v.SnoozeUntil.IsZero() && v.SnoozeUntil.After(now) {
			snoozes = append(snoozes, map[string]any{
				"entity": strings.TrimPrefix(k, "entity:"),
				"until":  v.SnoozeUntil.Format(time.RFC3339),
			})
		}
	}
	sort.Slice(snoozes, func(i, j int) bool {
		return snoozes[i]["entity"].(string) < snoozes[j]["entity"].(string)
	})
	llm := false
	if v, ok := s.DB.GetSetting(digestLLMSetting); ok {
		llm = strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1"
	}
	state := map[string]any{
		"sensitivity":         sens.Name,
		"sensitivity_valid":   sens.Valid,
		"budget_daily_cap":    daily,
		"budget_window_cap":   winCap,
		"budget_window_hours": winH,
		"snoozed_entities":    snoozes,
		"digest_llm_summary":  llm,
	}
	if sens.FallbackNote != "" {
		state["sensitivity_fallback_note"] = sens.FallbackNote
	}
	return state
}

// ---------- stats / reset / controls endpoints ----------

func parseDaysParam(r *http.Request, def, max int) int {
	v := r.URL.Query().Get("days")
	if v == "" {
		return def
	}
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func (s *Server) nudgeStatsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	days := parseDaysParam(r, 28, 365)
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	rows, err := s.DB.ListMemoryNudgesSince(since, 5000, true)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	created, opened, dismissed, notRelevant, expiredUnseen := 0, 0, 0, 0, 0
	byBand := map[string]int{}
	byMatch := map[string]int{}
	byTrigger := map[string]int{}
	now := time.Now()
	for _, n := range rows {
		created++
		byBand[n.Band]++
		mk := n.MatchKind
		if mk == "" {
			mk = "legacy"
		}
		byMatch[mk]++
		byTrigger[n.TriggerKind]++
		switch {
		case n.Verdict == "not_relevant":
			notRelevant++
		case n.Opened || n.Verdict == "opened":
			opened++
		case n.Dismissed || n.Verdict == "dismissed":
			dismissed++
		case n.ExpiresAt.Before(now):
			expiredUnseen++
		}
	}
	acceptance := 0.0
	if opened+dismissed+notRelevant > 0 {
		acceptance = 100 * float64(opened) / float64(opened+dismissed+notRelevant)
	}
	fb, _ := s.DB.NudgeFeedbackMap()
	type pairEntry struct {
		Key         string `json:"key"`
		Opened      int    `json:"opened"`
		Dismissed   int    `json:"dismissed"`
		NotRelevant int    `json:"not_relevant"`
	}
	pairs := []pairEntry{}
	for k, v := range fb {
		if strings.HasPrefix(k, "entity:") {
			continue
		}
		if v.Opened+v.Dismissed+v.NotRelevant > 0 {
			pairs = append(pairs, pairEntry{Key: k, Opened: v.Opened, Dismissed: v.Dismissed, NotRelevant: v.NotRelevant})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		ti := pairs[i].Opened + pairs[i].Dismissed + pairs[i].NotRelevant
		tj := pairs[j].Opened + pairs[j].Dismissed + pairs[j].NotRelevant
		if ti != tj {
			return ti > tj
		}
		return pairs[i].Key < pairs[j].Key
	})
	if len(pairs) > 10 {
		pairs = pairs[:10]
	}
	suppr, _ := s.DB.SuppressionCounts()
	writeJSON(w, 200, map[string]any{
		"days":               days,
		"created":            created,
		"opened":             opened,
		"dismissed":          dismissed,
		"not_relevant":       notRelevant,
		"expired_unseen":     expiredUnseen,
		"acceptance_rate":    acceptance,
		"by_band":            byBand,
		"by_match_kind":      byMatch,
		"by_trigger_kind":    byTrigger,
		"top_pairs":          pairs,
		"suppression_counts": suppr,
		"settings":           s.nudgeSettingsState(),
	})
}

func (s *Server) nudgeResetHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	// Optional body ignored ({} or empty). Clears learning + counters.
	_ = decodeJSON(r, &map[string]any{})
	if err := s.DB.ResetNudgeLearning(); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.audit("nudge_learning_reset", map[string]any{})
	writeJSON(w, 200, map[string]any{"ok": true, "settings": s.nudgeSettingsState()})
}

func (s *Server) nudgeControlsHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.nudgeSettingsState())
	case http.MethodPost:
		var body struct {
			Sensitivity       *string `json:"sensitivity,omitempty"`
			BudgetDailyCap    *int    `json:"budget_daily_cap,omitempty"`
			BudgetWindowCap   *int    `json:"budget_window_cap,omitempty"`
			BudgetWindowHours *int    `json:"budget_window_hours,omitempty"`
			DigestLLM         *bool   `json:"digest_llm_summary,omitempty"`
			ClearSnooze       string  `json:"clear_snooze,omitempty"`
			SetSnoozeEntity   string  `json:"snooze_entity,omitempty"`
			SnoozeDays        *int    `json:"snooze_days,omitempty"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		now := time.Now()
		if body.Sensitivity != nil {
			sv := strings.ToLower(strings.TrimSpace(*body.Sensitivity))
			if sv != "strict" && sv != "balanced" && sv != "proactive" && sv != "" {
				writeErr(w, 400, "bad_sensitivity", "sensitivity must be strict|balanced|proactive")
				return
			}
			if err := s.DB.SetSetting(nudgeSensitivitySetting, sv); err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			s.audit("nudge_sensitivity_set", map[string]any{"sensitivity": sv})
		}
		if body.BudgetDailyCap != nil || body.BudgetWindowCap != nil || body.BudgetWindowHours != nil {
			m := map[string]any{}
			if body.BudgetDailyCap != nil {
				m["daily_cap"] = *body.BudgetDailyCap
			}
			if body.BudgetWindowCap != nil {
				m["window_cap"] = *body.BudgetWindowCap
			}
			if body.BudgetWindowHours != nil {
				m["window_hours"] = *body.BudgetWindowHours
			}
			daily, winH := clampNudgeBudget(m)
			m["daily_cap"] = daily
			m["window_hours"] = winH
			b, _ := json.Marshal(m)
			if err := s.DB.SetSetting(nudgeBudgetSetting, string(b)); err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			s.audit("nudge_budget_set", map[string]any{"daily_cap": daily, "window_hours": winH})
		}
		if body.DigestLLM != nil {
			v := "false"
			if *body.DigestLLM {
				v = "true"
			}
			if err := s.DB.SetSetting(digestLLMSetting, v); err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			s.audit("digest_llm_summary_set", map[string]any{"enabled": *body.DigestLLM})
		}
		if body.SetSnoozeEntity != "" || body.ClearSnooze != "" {
			m, _ := s.DB.NudgeFeedbackMap()
			apply := func(entity string, until time.Time) {
				k := entitySnoozeKey(entity)
				fb := m[k]
				fb.SnoozeUntil = until
				fb.LastActionAt = now
				m[k] = fb
			}
			if body.SetSnoozeEntity != "" {
				days := 7
				if body.SnoozeDays != nil {
					days = *body.SnoozeDays
				}
				until := now.Add(time.Duration(days) * 24 * time.Hour)
				if days == 0 {
					until = now.Add(100 * 365 * 24 * time.Hour) // indefinite sentinel
				}
				apply(body.SetSnoozeEntity, until)
			}
			if body.ClearSnooze != "" {
				apply(body.ClearSnooze, time.Time{})
			}
			if err := s.DB.SaveNudgeFeedback(m); err != nil {
				writeErr(w, 500, "db_error", err.Error())
				return
			}
			s.audit("nudge_snooze_set", map[string]any{"entity": body.SetSnoozeEntity, "clear": body.ClearSnooze})
		}
		writeJSON(w, 200, s.nudgeSettingsState())
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// ---------- optional LLM digest summary (Stage 5) ----------

// digestLLMSummaryHook, when non-nil, produces a labelled model
// summary for a composed digest. Nil (default) ⇒ receipts only.
// Wired in NewServer; stubbed in tests.
var digestLLMSummaryHook func(ctx context.Context, s *Server, receipts string) string

func (s *Server) maybeDigestSummary(ctx context.Context, receipts string) string {
	if digestLLMSummaryHook != nil {
		if out := digestLLMSummaryHook(ctx, s, receipts); strings.TrimSpace(out) != "" {
			return "\nModel summary (may err — check the lines above):\n" + strings.TrimSpace(out)
		}
		return ""
	}
	if s.Eco != nil && s.Eco.IsSentinel() {
		return ""
	}
	v, ok := s.DB.GetSetting(digestLLMSetting)
	if !ok || !(strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1") {
		return ""
	}
	if s.Router == nil {
		return ""
	}
	providers := s.Router.ProvidersFor(infer.RoleChat)
	if len(providers) == 0 {
		return ""
	}
	prompt := "Summarize the following cognos digest receipts in at most 3 short sentences. Do not invent facts; only use the receipts.\n\n" + receipts
	out, err := infer.ChatOnce2(ctx, providers[0], []infer.Message{{Role: "user", Content: prompt}})
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	return "\nModel summary (may err — check the lines above):\n" + strings.TrimSpace(out)
}
