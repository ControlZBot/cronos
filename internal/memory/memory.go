// Package memory implements consolidation (heuristic + LLM-JSON extraction),
// the privacy redactor, and the token-budget context packer.
package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"cognos/internal/instruction"
	"cognos/internal/store"
)

// ---------- shared types ----------

type Fact struct {
	Subject    string  `json:"subject"`
	Predicate  string  `json:"predicate"`
	Object     string  `json:"object"`
	Kind       string  `json:"kind,omitempty"`
	Confidence float64 `json:"confidence"`
}

type Extraction struct {
	Facts       []Fact   `json:"facts"`
	Decisions   []string `json:"decisions"`
	Preferences []string `json:"preferences"`
	OpenTasks   []string `json:"open_tasks"`
	Entities    []string `json:"entities"`
}

// ---------- heuristic extractor (offline, deterministic) ----------

var (
	portRe     = regexp.MustCompile(`(?i)([A-Za-z0-9 _./-]{2,40}?)\s+(?:listens?\s+on|is on|runs?\s+on|bound to)\s+port\s+(\d{2,5})`)
	verRe      = regexp.MustCompile(`(?i)([A-Za-z0-9 ._-]{2,40}?)\s+version\s+(\d[\w .-]{0,24})`)
	locRe      = regexp.MustCompile(`(?i)([A-Za-z0-9 _./-]{2,40}?)\s+(?:lives?|sits?|is stored|installed)\s+(?:at|in|under)\s+([^\s,.]+)`)
	decRe      = regexp.MustCompile(`(?i)(?:decided|going with|chosen|choice is|we(?:'re| are)?\s+(?:using|going with)|chosen stack|architecture)[^.!?]{0,120}`)
	prefRe     = regexp.MustCompile(`(?i)(?:prefer|prefers|liked? to (?:use|have)|wants?|keep it)\s+(.{3,90})`)
	taskRe     = regexp.MustCompile(`(?i)(?:todo|remember to|need to|have to|must fix|open task)[:\s]+(.{3,120})`)
	usesRe     = regexp.MustCompile(`(?i)([A-Za-z0-9 _-]{2,30})\s+(?:uses|built with|powered by)\s+([A-Za-z0-9 ._-]{2,40})`)
	capRe      = regexp.MustCompile(`\b([A-Z][a-zA-Z0-9]{2,}(?:\s+[A-Z][a-zA-Z0-9]{2,})?)\b`)
	sentenceRe = regexp.MustCompile(`[^.!?]+[.!?]?`)
)

// HeuristicExtract applies deterministic rules to text. Every fact is capped at
// confidence 0.6 and tagged provenance=heuristic by callers.
func HeuristicExtract(text string) Extraction {
	var ex Extraction
	sentences := sentenceRe.FindAllString(text, -1)
	seenFact := map[string]bool{}
	add := func(s, p, o, kind string, conf float64) {
		s = cleanName(s)
		o = cleanName(o)
		if s == "" || o == "" {
			return
		}
		k := strings.ToLower(s + "|" + p + "|" + o)
		if seenFact[k] {
			return
		}
		seenFact[k] = true
		if conf > 0.6 {
			conf = 0.6
		}
		ex.Facts = append(ex.Facts, Fact{Subject: s, Predicate: p, Object: o, Kind: kind, Confidence: conf})
	}
	for _, s := range sentences {
		if m := portRe.FindStringSubmatch(s); m != nil {
			add(m[1], "listens_on_port", m[2], "value", 0.55)
		}
		if m := verRe.FindStringSubmatch(s); m != nil {
			add(m[1], "version_is", m[2], "value", 0.55)
		}
		if m := locRe.FindStringSubmatch(s); m != nil {
			add(m[1], "located_at", m[2], "value", 0.5)
		}
		if m := usesRe.FindStringSubmatch(s); m != nil {
			add(m[1], "uses", m[2], "concept", 0.5)
		}
		if m := decRe.FindString(s); m != "" {
			t := strings.TrimSpace(m)
			if t != "" {
				ex.Decisions = append(ex.Decisions, capRunes(t, 180))
			}
		}
		if m := prefRe.FindStringSubmatch(s); m != nil {
			p := strings.TrimSpace(m[1])
			ex.Preferences = append(ex.Preferences, capRunes(p, 140))
			add("user", "prefers", p, "value", 0.5)
		}
		if m := taskRe.FindStringSubmatch(s); m != nil {
			t := strings.TrimSpace(m[1])
			ex.OpenTasks = append(ex.OpenTasks, capRunes(t, 160))
		}
		for _, cm := range capRe.FindAllStringSubmatch(s, -1) {
			name := strings.TrimSpace(cm[1])
			if name == "" || isStopword(name) {
				continue
			}
			ex.Entities = append(ex.Entities, name)
		}
	}
	ex.Entities = dedupe(ex.Entities)
	return ex
}

func cleanName(s string) string {
	s = strings.TrimSpace(s)
	// Strip consolidator turn prefixes like "[user #3]".
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "]"); i >= 0 {
			s = strings.TrimSpace(s[i+1:])
		}
	}
	s = strings.Trim(s, " .,:;!?\"'`")
	// Strip leading articles/discourse markers that regex windows often
	// capture ("actually cognos" must normalize to entity "cognos" so
	// contradictions land on the same subject).
	lower := strings.ToLower(s)
	prefixes := []string{
		"the ", "a ", "an ", "it is ", "this is ", "that is ",
		"actually ", "so ", "now ", "then ", "also ", "well ",
		"ok ", "okay ", "and ", "but ", "btw ", "hmm ",
		"note: ", "update: ", "correction: ",
	}
	changed := true
	for changed {
		changed = false
		for _, p := range prefixes {
			if strings.HasPrefix(lower, p) {
				s = s[len(p):]
				lower = strings.ToLower(s)
				changed = true
			}
		}
	}
	s = strings.Trim(s, " .,:;!?\"'`")
	if len(s) > 60 {
		s = s[:60]
	}
	return strings.TrimSpace(s)
}

func capRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		k := strings.ToLower(s)
		if !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

var stopNames = map[string]bool{
	"the": true, "and": true, "but": true, "for": true, "with": true, "this": true,
	"that": true, "have": true, "will": true, "use": true, "using": true, "run": true,
}

func isStopword(s string) bool { return stopNames[strings.ToLower(s)] }

// ---------- LLM extraction (strict JSON + one repair retry) ----------

const extractPrompt = `Extract memory from the conversation turns below. Output ONLY a JSON object, no prose, no markdown fences:
{"facts":[{"subject":"string","predicate":"string","object":"string","kind":"value|concept|person|place|tool|project","confidence":0.0}],"decisions":["string"],"preferences":["string"],"open_tasks":["string"],"entities":["string"]}
Rules: facts are atomic triples. Preferences/decisions/tasks are short phrases. Omit secrets and credentials. Confidences 0..1 (be conservative: <=0.85 unless explicit). Turns:
`

// Extractor abstracts the LLM call so tests can stub it. fn receives the user
// prompt and must return the model text.
type Extractor func(ctx context.Context, prompt string) (string, error)

// ExtractLLM runs the LLM extractor with one JSON-repair retry. On total
// failure it returns an error; callers fall back to the heuristic extractor.
func ExtractLLM(ctx context.Context, turns string, ex Extractor) (Extraction, error) {
	prompt := extractPrompt + "\n" + turns
	out, err := ex(ctx, prompt)
	if err != nil {
		return Extraction{}, err
	}
	ext, err := parseExtractionJSON(out)
	if err == nil {
		return ext, nil
	}
	// Repair retry: ask the model to fix its JSON.
	repair := "Your previous reply was not valid JSON conforming to the schema. Reply again with ONLY the JSON object, no markdown, no commentary.\nPrevious reply:\n" + capRunes(out, 4000)
	out2, err := ex(ctx, repair)
	if err != nil {
		return Extraction{}, err
	}
	return parseExtractionJSON(out2)
}

func parseExtractionJSON(s string) (Extraction, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end < start {
		return Extraction{}, fmt.Errorf("no JSON object found")
	}
	var ext Extraction
	if err := json.Unmarshal([]byte(s[start:end+1]), &ext); err != nil {
		return Extraction{}, err
	}
	for i := range ext.Facts {
		if ext.Facts[i].Confidence < 0 {
			ext.Facts[i].Confidence = 0
		}
		if ext.Facts[i].Confidence > 1 {
			ext.Facts[i].Confidence = 1
		}
	}
	return ext, nil
}

// ---------- consolidator ----------

// Service ties the store to extraction; used by the API and scheduler.
type Service struct {
	DB        *store.DB
	Extractor Extractor // nil ⇒ heuristic only
	// Embedder embeds text for episode/document indexing; nil ⇒ hash fallback.
	Embedder func(string) (store.Embedding, error)
	// OnFactLearned (v3.7) fires after a fact upsert during consolidation:
	// (relationID, "subject predicate object"). Nil ⇒ unhooked.
	OnFactLearned func(relationID int64, text string)

	// GateFn (v3.2 eco) pauses the writer loop in sentinel: episodes stay
	// pending (cursor untouched) and flush at catch-up. Nil ⇒ always run.
	GateFn func() bool

	// HeavyExtractor (v3.9 cascade-lite): escalates low-confidence
	// heuristic extraction to the heavy role. Nil ⇒ heuristic stands.
	// Never consulted in sentinel (GateFn false) — see ConsolidateSession.
	HeavyExtractor Extractor
	// CascadeNotes collects escalation routing notes (test-visible).
	CascadeNotes []string

	// Writer queue: consolidations are serialized (one at a time) and
	// coalesced per session — chat turns fire consolidation fire-and-forget,
	// so without this, bursts race on the cursor/graph writes.
	qMu      sync.Mutex
	qPending map[int64]bool
	qRunning bool
	qWake    chan struct{}
}

// EnqueueConsolidation schedules a session consolidation on the writer loop
// (coalesced; non-blocking). Safe to call from hot paths.
func (s *Service) EnqueueConsolidation(sessionID int64) {
	s.qMu.Lock()
	if s.qPending == nil {
		s.qPending = map[int64]bool{}
		s.qWake = make(chan struct{}, 1)
	}
	s.qPending[sessionID] = true
	if !s.qRunning {
		s.qRunning = true
		go s.writerLoop()
	}
	wake := s.qWake
	s.qMu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (s *Service) writerLoop() {
	for {
		// Eco sentinel pause (v3.2): leave work pending (cursor untouched)
		// and stop the loop; catch-up re-enqueues via EnqueueConsolidation.
		if s.GateFn != nil && !s.GateFn() {
			s.qMu.Lock()
			s.qRunning = false
			s.qMu.Unlock()
			return
		}
		s.qMu.Lock()
		if len(s.qPending) == 0 {
			s.qRunning = false
			s.qMu.Unlock()
			return
		}
		var sid int64
		for id := range s.qPending {
			sid = id
			break
		}
		delete(s.qPending, sid)
		s.qMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		_, _ = s.ConsolidateSession(ctx, sid)
		cancel()
	}
}

// ConsolidateSession processes episodes after the cursor for one session.
// Idempotent: re-runs over the same range dedupe via graph upsert semantics.
func (s *Service) ConsolidateSession(ctx context.Context, sessionID int64) (int, error) {
	cursor := s.DB.ConsolidationCursor(sessionID)
	eps, err := s.DB.EpisodesAfter(sessionID, cursor, 200)
	if err != nil {
		return 0, err
	}
	if len(eps) == 0 {
		// Still refresh the summary with current graph state.
		return 0, s.refreshSummary(ctx, sessionID, nil)
	}
	var b strings.Builder
	for _, e := range eps {
		fmt.Fprintf(&b, "[%s #%d] %s\n", e.Role, e.ID, e.Content)
	}
	turns := b.String()

	var ext Extraction
	provenance := "heuristic"
	if s.Extractor != nil {
		if e2, err := ExtractLLM(ctx, turns, s.Extractor); err == nil {
			ext, provenance = e2, "llm"
		} else {
			ext = HeuristicExtract(turns)
		}
	} else {
		ext = HeuristicExtract(turns)
	}
	// v3.9 cascade-lite: heuristic-only results with low confidence
	// escalate to the heavy role — only when Eco is active and NOT
	// sentinel (GateFn true/nil), and only on low-confidence output.
	if provenance == "heuristic" && s.HeavyExtractor != nil && (s.GateFn == nil || s.GateFn()) {
		lowConf := false
		for _, f := range ext.Facts {
			if f.Confidence < 0.6 {
				lowConf = true
				break
			}
		}
		if lowConf || len(ext.Facts) == 0 {
			if e2, err := ExtractLLM(ctx, turns, s.HeavyExtractor); err == nil && len(e2.Facts) > 0 {
				ext, provenance = e2, "llm-heavy"
				s.CascadeNotes = append(s.CascadeNotes, "cascade-lite: heuristic low-conf escalated to heavy role")
			} else {
				s.CascadeNotes = append(s.CascadeNotes, "cascade-lite: heavy unavailable — heuristic result kept (labelled)")
			}
		}
	}
	_ = provenance // confidence caps + events carry the distinction; stored facts keep source via episode link

	provID := eps[0].ID
	for _, f := range ext.Facts {
		// Single-valued predicates contradict old facts (store handles it).
		rel, _, _ := s.DB.UpsertRelation(f.Subject, f.Predicate, f.Object, f.Kind, f.Confidence, provID, provenance)
		if s.OnFactLearned != nil && rel != nil {
			s.OnFactLearned(rel.ID, f.Subject+" "+f.Predicate+" "+f.Object)
		}
	}
	// Decisions/preferences/tasks become pinned-able facts under the user.
	for _, d := range ext.Decisions {
		if d != "" {
			_, _, _ = s.DB.UpsertRelation("project", "decision", capRunes(d, 180), "concept", 0.5, provID, provenance)
		}
	}
	for _, p := range ext.Preferences {
		if p != "" {
			_, _, _ = s.DB.UpsertRelation("user", "prefers", capRunes(p, 140), "value", 0.5, provID, provenance)
		}
	}
	for _, t := range ext.OpenTasks {
		if t != "" {
			_, _, _ = s.DB.UpsertRelation("project", "open_task", capRunes(t, 160), "concept", 0.45, provID, provenance)
		}
	}
	for _, en := range ext.Entities {
		if en != "" && len([]rune(en)) <= 60 {
			_, _ = s.DB.EnsureEntity("concept", en)
		}
	}

	// Graph embeddings (v3.1): refresh vectors for touched entities/relations
	// so hybrid graph retrieval has dense signal. Best-effort, bounded.
	go func() { _, _ = s.DB.RefreshAllGraphEmbeddings(s.Embedder, 200) }()

	// Conversation indexing (v3.1): raw turns become searchable chunks so a
	// later chat can recall the actual words, not just extracted facts.
	s.IndexEpisodes(eps)

	lastID := eps[len(eps)-1].ID
	if err := s.DB.SetConsolidationCursor(sessionID, lastID); err != nil {
		return 0, err
	}
	if err := s.refreshSummary(ctx, sessionID, eps); err != nil {
		return len(eps), err
	}
	return len(eps), nil
}

// IndexEpisodes chunks+embeds user/assistant turns into the vault (idempotent).
func (s *Service) IndexEpisodes(eps []store.Episode) int {
	n := 0
	for _, e := range eps {
		if c, err := s.DB.IndexEpisodeChunks(e, s.Embedder); err == nil {
			n += c
		}
	}
	return n
}

// BackfillEpisodes indexes historical episodes lacking chunks (resumable).
// Returns how many episodes were newly indexed this pass.
func (s *Service) BackfillEpisodes(limit int) (int, error) {
	eps, err := s.DB.UnindexedEpisodes(limit)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, e := range eps {
		if _, err := s.DB.IndexEpisodeChunks(e, s.Embedder); err == nil {
			done++
		}
	}
	return done, nil
}

func (s *Service) refreshSummary(ctx context.Context, sessionID int64, eps []store.Episode) error {
	// Extractive summary: pinned/active facts + open tasks + latest intents.
	// Labeled extractive in the DB (see store.RefreshSummary callers/UI).
	rels, err := s.DB.ActiveRelationsFiltered("", "", 24)
	if err != nil {
		return err
	}
	var b strings.Builder
	if len(rels) > 0 {
		b.WriteString("Active facts: ")
		parts := make([]string, 0, len(rels))
		for _, r := range rels {
			parts = append(parts, fmt.Sprintf("%s %s %s", r.Subject, r.Predicate, r.Object))
		}
		b.WriteString(strings.Join(parts, "; "))
		b.WriteString(". ")
	}
	if len(eps) > 0 {
		var intents []string
		for i := len(eps) - 1; i >= 0 && len(intents) < 3; i-- {
			if eps[i].Role == "user" {
				intents = append(intents, capRunes(strings.TrimSpace(eps[i].Content), 120))
			}
		}
		if len(intents) > 0 {
			b.WriteString("Recent user intents: ")
			b.WriteString(strings.Join(intents, " | "))
		}
	}
	sum := strings.TrimSpace(b.String())
	if sum == "" {
		return nil
	}
	upTo := int64(0)
	if len(eps) > 0 {
		upTo = eps[len(eps)-1].ID
	} else {
		upTo = s.DB.ConsolidationCursor(sessionID)
	}
	return s.DB.SetRollingSummary(sessionID, upTo, sum, "extractive")
}

// ---------- privacy redactor ----------

type RedactRule struct {
	Name  string
	Re    *regexp.Regexp
	Mask  func(match string, groups []string) string
	Group int // capture group to mask (0 = whole match)
}

var defaultRules []RedactRule

func init() {
	mk := func(name, pat string, group int, mask func(string) string) RedactRule {
		return RedactRule{Name: name, Re: regexp.MustCompile(pat), Group: group, Mask: func(m string, _ []string) string { return mask(m) }}
	}
	partial := func(m string) string {
		if len(m) <= 8 {
			return "▓▓▓"
		}
		return m[:4] + "…" + m[len(m)-4:]
	}
	full := func(string) string { return "▓▓▓" }
	defaultRules = []RedactRule{
		mk("pem_private_key", `(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`, 0, full),
		mk("openai_key", `\bsk-[A-Za-z0-9_-]{16,}\b`, 0, partial),
		mk("github_token", `\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9_]{20,}\b`, 0, partial),
		mk("bearer", `(?i)\bBearer\s+[A-Za-z0-9._-]{12,}`, 0, func(m string) string {
			i := strings.IndexByte(m, ' ')
			return m[:i+1] + partial(strings.TrimSpace(m[i+1:]))
		}),
		mk("aws_access_key", `\bAKIA[0-9A-Z]{16}\b`, 0, partial),
		mk("private_path", `/data/data/[A-Za-z0-9._-]+/[^\s"']*`, 0, func(m string) string {
			parts := strings.Split(m, "/")
			return "▓▓▓/" + parts[len(parts)-1]
		}),
		mk("storage_path", `/storage/emulated/0/[^\s"']*`, 0, func(m string) string {
			parts := strings.Split(m, "/")
			return "▓▓▓/" + parts[len(parts)-1]
		}),
		mk("long_hex_secret", `\b[0-9a-fA-F]{48,}\b`, 0, func(m string) string {
			// Entropy gate: shannon entropy > 3.8 bits/char → treat as secret.
			if entropy(m) > 3.8 {
				return partial(m)
			}
			return m
		}),
	}
}

func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	for _, r := range s {
		counts[r]++
	}
	n := float64(len([]rune(s)))
	var h float64
	for _, c := range counts {
		p := float64(c) / n
		h -= p * log2(p)
	}
	return h
}

func log2(x float64) float64 {
	return math.Log2(x)
}

// Redact masks secrets in text. Returns redacted text and per-rule hit counts.
func Redact(text string) (string, map[string]int) {
	hits := map[string]int{}
	out := text
	for _, r := range defaultRules {
		out = r.Re.ReplaceAllStringFunc(out, func(m string) string {
			// Re-run with submatches for group-aware masks.
			sub := r.Re.FindStringSubmatch(m)
			target := m
			if r.Group >= 0 && r.Group < len(sub) && r.Group != 0 {
				target = sub[r.Group]
			}
			masked := r.Mask(target, sub)
			if masked == target {
				return m
			}
			hits[r.Name]++
			if r.Group == 0 {
				return masked
			}
			// Replace only the group occurrence inside the match.
			return strings.Replace(m, target, masked, 1)
		})
	}
	return out, hits
}

// ---------- context packer ----------

// PackInput is everything the packer may use; missing pieces are fine.
type PackInput struct {
	BudgetTokens int
	System       string
	Device       string
	SessionID    int64
	Query        string
	RecentTurns  []store.Episode // chronological
	MaxRecent    int             // 0 ⇒ default 10
	// Now (v3.2 persistent clock): zero ⇒ time.Now(). Injected by chat
	// handlers; tests pin it for deterministic clock lines.
	Now time.Time
	// SessionStartedAt (v3.2): zero ⇒ derived from the first kept turn.
	SessionStartedAt time.Time
	// ExcludeEpisodeIDs are dropped from the packed turns (sensitivity:
	// cloud-bound requests must not carry flagged episodes). Recorded in
	// trace.DroppedTurns so the exclusion is auditable, never silent.
	ExcludeEpisodeIDs map[int64]bool
	// Embedder (v3.9): real query embedder when configured; nil ⇒ hash
	// fallback (recorded honestly in trace.EmbedderMode).
	Embedder func(string) (store.Embedding, error)
	// ActiveTag restricts dense candidates to one embedding tag (v3.9).
	ActiveTag string
	// Instruction OS (Cronos): surface/mode/tier select the constitution
	// form and domain packs; Device remains the legacy raw device section
	// and is kept verbatim for compatibility when provided.
	Surface      string
	Mode         string
	ModelTier    string
	ToolCount    int
	HighAccess   bool
	TaskActive   bool
	TaskSummary  string
	BatteryPct   int
	BatteryKnown bool
	Charging     bool
	ThermalC     float64
	ThermalKnown bool
	Network      string
	StepBudget   int
	// SystemOverride, when set, replaces the whole L0 constitution. It is
	// reserved for tests and explicit interop callers that already supply a
	// complete system contract; normal chat never sets it.
	SystemOverride bool
}

// TraceSection describes one packed section.
type TraceSection struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
	Items  int    `json:"items"`
}

// Trace is the auditable context_trace stored with every episode.
type Trace struct {
	Mode      string `json:"mode,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	// TTFTMs (v4.1): time from attempt start to first streamed delta.
	// TokensPerSec is measured over the generation window (latency−TTFT)
	// when known, so prefill/queue time doesn't masquerade as decode rate.
	TTFTMs        int64          `json:"ttft_ms,omitempty"`
	TokensPerSec  float64        `json:"tokens_per_sec,omitempty"`
	BudgetTokens  int            `json:"budget_tokens"`
	Sections      []TraceSection `json:"sections"`
	DroppedTurns  []int64        `json:"dropped_turns,omitempty"`
	GraphTriples  []string       `json:"graph_triples,omitempty"`
	RAGHits       []RAGHitTrace  `json:"rag_hits,omitempty"`
	Tools         []string       `json:"tools,omitempty"`
	RoutingNotes  []string       `json:"routing_notes,omitempty"`
	RedactionHits map[string]int `json:"redaction_hits,omitempty"`
	SummaryMode   string         `json:"summary_mode,omitempty"`
	HeuristicMode bool           `json:"heuristic_mode,omitempty"`
	// Cross-chat conversation recall (v3.1): other-session turns retrieved.
	CrossChatHits []RAGHitTrace `json:"cross_chat_hits,omitempty"`
	RecallMode    string        `json:"recall_mode,omitempty"` // lexical|dense|hybrid
	// EmbedderMode (v3.9): real|hash_fallback — which embedder served the query.
	EmbedderMode string `json:"embedder_mode,omitempty"`
	// Clock (v3.2): the exact [Clock] line injected into the payload.
	Clock string `json:"clock,omitempty"`
	// ProfileApplied (final UI pass): user profile text was packed into
	// the system section. Boolean only — instructions never enter traces.
	ProfileApplied bool `json:"profile_applied,omitempty"`
	// Instruction OS (Cronos): which layers were compiled this turn.
	InstructionMode  string   `json:"instruction_mode,omitempty"`
	InstructionPacks []string `json:"instruction_packs,omitempty"`
	Surface          string   `json:"surface,omitempty"`
	RoutingMode      string   `json:"routing_mode,omitempty"`
}

// RAGHitTrace is one retrieved chunk in the trace.
type RAGHitTrace struct {
	ChunkID   int64   `json:"chunk_id"`
	Score     float64 `json:"score"`
	BM25Rank  int     `json:"bm25_rank,omitempty"`
	DenseRank int     `json:"dense_rank,omitempty"`
	Preview   string  `json:"preview"`
}

// personaDefault is retained as the historical fallback name. The live L0
// constitution now comes from internal/instruction so chat, agent, and
// interop turns share one identity and one set of hard rules.
const personaDefault = `You are Cronos, the assistant inside the Cronos autonomous OS on this phone. Be precise, act with tools when useful, cite memory when you use it, and say plainly when something is unavailable. Never invent telemetry, files, or results.`

// EstTokens is the documented char/4 heuristic (provider usage wins when known).
func EstTokens(s string) int {
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

// Pack assembles the system+user message payload within budget and returns the
// packed text blocks plus an auditable Trace. Pure function — unit-testable.
// v3.9 rollover guarantee: unused section allocation flows into RecentTurns
// (remain = budget − used), so sections that underfill never waste budget;
// priority order system > device > graph > rag > summary > recent is kept.
func Pack(db *store.DB, in PackInput) (system string, user string, trace Trace, err error) {
	budget := in.BudgetTokens
	if budget <= 0 {
		budget = 4096
	}
	trace.BudgetTokens = budget
	// Persistent clock (v3.2): resolve now once; everything downstream
	// (clock block, gap markers, relative provenance) shares it.
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	// Instruction OS: compile L0 constitution + caller system (below L0)
	// + profile (style only) + L1 runtime envelope. Caller-supplied system
	// text (interop/agent goals) is preserved in its historical position
	// unless SystemOverride asks for a verbatim replacement.
	packs := instruction.SelectPacks(in.Query, in.Surface)
	trace.InstructionPacks = packs
	trace.Surface = in.Surface
	trace.RoutingMode = in.Mode
	var sysText string
	if in.SystemOverride && in.System != "" {
		sysText = in.System
		trace.InstructionMode = "override"
	} else {
		constText, form := instruction.ConstitutionForBudget(in.ModelTier, budget)
		sysText = constText
		trace.InstructionMode = "layered:" + form
		if strings.TrimSpace(in.System) != "" {
			sysText = sysText + "\n\n[Caller system contract — below constitution]\n" + in.System
		}
	}
	// User profile (final UI pass): nickname/tone/custom instructions sit
	// BELOW the constitution — user text shapes style, never replaces the
	// honesty/trust contract.
	profileText := ""
	if db != nil {
		profileText = db.ProfileText()
	}
	if profileText != "" {
		sysText = sysText + "\n\n" + profileText
		trace.ProfileApplied = true
	}
	{
		envText := instruction.RenderEnvelope(instruction.Envelope{
			Surface: instruction.Surface(in.Surface), Mode: instruction.Mode(in.Mode),
			ModelTier: in.ModelTier, ToolCount: in.ToolCount,
			BatteryPct: in.BatteryPct, BatteryKnown: in.BatteryKnown, Charging: in.Charging,
			ThermalC: in.ThermalC, ThermalKnown: in.ThermalKnown, Network: in.Network,
			TaskActive: in.TaskActive, TaskSummary: in.TaskSummary,
			BudgetTokens: budget, StepBudget: in.StepBudget, HighAccess: in.HighAccess,
		})
		sysText = sysText + "\n\n" + envText
	}
	sysTok := EstTokens(sysText)
	// Allocation percentages (EXPANDED_SPEC §5.3).
	alloc := map[string]int{
		"system":  int(float64(budget) * 0.12),
		"device":  int(float64(budget) * 0.05),
		"graph":   int(float64(budget) * 0.20),
		"rag":     int(float64(budget) * 0.30),
		"summary": int(float64(budget) * 0.10),
	}
	if alloc["system"] < sysTok {
		alloc["system"] = sysTok // system always fits; budget is a soft cap for it
	}

	sections := []TraceSection{{Name: "system", Tokens: sysTok, Items: 1}}

	// Device section.
	deviceText := in.Device
	devTok := EstTokens(deviceText)
	if devTok > alloc["device"] && alloc["device"] > 0 {
		deviceText = truncateToTokens(deviceText, alloc["device"])
		devTok = EstTokens(deviceText)
	}
	if deviceText != "" {
		sections = append(sections, TraceSection{Name: "device", Tokens: devTok, Items: 1})
	}

	used := sysTok + devTok
	coreBlocksRendered := ""

	// v4 core blocks (working memory): pinned user-model/project/intent
	// text that always rides first. Allocation is carved from graph+rag
	// (the two largest flexible sections) so the total budget is unchanged;
	// truncation is recorded in the trace, never silent.
	if db != nil {
		if cbText := db.CoreBlocksText(); cbText != "" {
			cbAlloc := int(float64(budget) * 0.08)
			cbTok := EstTokens(cbText)
			if cbTok > cbAlloc {
				cbText = truncateToTokens(cbText, cbAlloc)
				cbTok = EstTokens(cbText)
			}
			if cbTok > 0 {
				// Carve from graph/rag allocations proportionally.
				graphCut := alloc["graph"] * cbTok / (alloc["graph"] + alloc["rag"] + 1)
				ragCut := cbTok - graphCut
				if alloc["graph"]-graphCut < 10 {
					graphCut = alloc["graph"]
					ragCut = cbTok - graphCut
				}
				alloc["graph"] -= graphCut
				alloc["rag"] -= ragCut
				if alloc["rag"] < 10 {
					alloc["rag"] = 10
				}
				sections = append(sections, TraceSection{Name: "core_blocks", Tokens: cbTok, Items: strings.Count(cbText, "\n") + 1})
				used += cbTok
				// Rendered with graph lines below via prefix (kept in-order:
				// system > device > core > graph > rag > summary > recent).
				_ = cbText
				// Stash for assembly: prepended to graphLines rendering.
				coreBlocksRendered = cbText
			}
		}
	}

	// Graph triples (v3.1): hybrid retrieval — keyword + dense cosine over
	// relation vectors + 1-hop neighbor expansion. Hop-1 facts are labeled.
	var triples []store.ScoredRelation
	if db != nil {
		qv := store.HashEmbedding(in.Query)
		trace.EmbedderMode = "hash_fallback"
		if in.Embedder != nil {
			if emb, err := in.Embedder(in.Query); err == nil && len(emb) > 0 {
				qv = emb
				trace.EmbedderMode = "real"
			}
		}
		triples = db.GraphRetrieveHybrid(in.Query, qv, 14)
	}
	var graphLines []string
	scopedGraphTok := 0
	for _, sr := range triples {
		r := sr.Relation
		line := fmt.Sprintf("- %s %s %s", r.Subject, r.Predicate, r.Object)
		if sr.Hop > 0 {
			line += "  (related via graph)"
		}
		t := EstTokens(line)
		if scopedGraphTok+t > alloc["graph"] && len(graphLines) > 0 {
			break
		}
		graphLines = append(graphLines, line)
		scopedGraphTok += t
		trace.GraphTriples = append(trace.GraphTriples, line)
	}
	if len(graphLines) > 0 {
		sections = append(sections, TraceSection{Name: "graph", Tokens: scopedGraphTok, Items: len(graphLines)})
		used += scopedGraphTok
	}

	// RAG chunks: knowledge documents + cross-chat conversation recall.
	// Episode chunks from OTHER sessions surface as cross-chat memory with
	// provenance; same-session episode chunks are already in RecentTurns.
	var hits []store.Hit
	if db != nil && in.Query != "" {
		// Cronos Stage 4: intent-routed retrieval (Memory vs Knowledge),
		// source-labelled via Hit.StoreKind/Title from decorateHits.
		routed, route, _ := db.SearchRouted(in.Query, 8, in.Embedder, in.ActiveTag, "")
		hits = routed
		trace.RoutingNotes = append(trace.RoutingNotes, "rag_route="+string(route))
	}
	var ragLines []string
	var crossLines []string
	ragTok, crossTok := 0, 0
	hasDense, hasLex := false, false
	for _, h := range hits {
		if h.VectorRank > 0 {
			hasDense = true
		}
		if h.BM25Rank > 0 {
			hasLex = true
		}
		tok := EstTokens(h.Text) + 8
		if h.EpisodeID > 0 {
			sess, when, ok := db.EpisodeProvenance(h.EpisodeID)
			if in.SessionID > 0 && ok && sess == in.SessionID {
				continue
			}
			if in.ExcludeEpisodeIDs != nil && in.ExcludeEpisodeIDs[h.EpisodeID] {
				trace.DroppedTurns = append(trace.DroppedTurns, h.EpisodeID)
				continue
			}
			// v3.2: compact absolute + relative provenance ("Tue 01:05, 2 days ago").
			prov := when
			if t := parseEpisodeTime(when); !t.IsZero() {
				prov = t.Format("Mon 15:04") + ", " + relativeAge(t, now)
			}
			line := fmt.Sprintf("- (session #%d, %s) %s", sess, prov, truncateRunes(h.Text, 600))
			if crossTok+tok > alloc["rag"] && len(crossLines) > 0 {
				continue
			}
			crossLines = append(crossLines, line)
			crossTok += tok
			trace.CrossChatHits = append(trace.CrossChatHits, RAGHitTrace{
				ChunkID: h.ChunkID, Score: h.RRFScore, BM25Rank: h.BM25Rank, DenseRank: h.VectorRank,
				Preview: truncateRunes(h.Text, 120),
			})
			continue
		}
		line := fmt.Sprintf("- [%s] %s", h.Source, truncateRunes(h.Text, 600))
		if ragTok+tok > alloc["rag"] && len(ragLines) > 0 {
			break
		}
		ragLines = append(ragLines, line)
		ragTok += tok
		trace.RAGHits = append(trace.RAGHits, RAGHitTrace{
			ChunkID: h.ChunkID, Score: h.RRFScore, BM25Rank: h.BM25Rank, DenseRank: h.VectorRank,
			Preview: truncateRunes(h.Text, 120),
		})
	}
	if len(ragLines) > 0 {
		sections = append(sections, TraceSection{Name: "rag", Tokens: ragTok, Items: len(ragLines)})
		used += ragTok
	}
	if len(crossLines) > 0 {
		sections = append(sections, TraceSection{Name: "cross_chat", Tokens: crossTok, Items: len(crossLines)})
		used += crossTok
		switch {
		case hasDense && hasLex:
			trace.RecallMode = "hybrid"
		case hasDense:
			trace.RecallMode = "dense"
		default:
			trace.RecallMode = "lexical"
		}
	}

	// Rolling summary.
	sumText := ""
	sumKind := ""
	if db != nil && in.SessionID > 0 {
		if s, kind, ok := db.GetRollingSummary(in.SessionID); ok {
			sumText = s
			sumKind = kind
		}
	}
	if sumText != "" {
		if EstTokens(sumText) > alloc["summary"] {
			sumText = truncateToTokens(sumText, alloc["summary"])
		}
		sections = append(sections, TraceSection{Name: "summary", Tokens: EstTokens(sumText), Items: 1})
		used += EstTokens(sumText)
		if sumKind != "" {
			trace.SummaryMode = sumKind
		} else {
			trace.SummaryMode = "extractive"
		}
	}

	// Recent turns: remainder, oldest dropped first (listed in trace).
	remain := budget - used
	if remain < int(float64(budget)*0.15) {
		remain = int(float64(budget) * 0.15)
	}
	maxRecent := in.MaxRecent
	if maxRecent <= 0 {
		maxRecent = 10
	}
	turns := in.RecentTurns
	if len(turns) > maxRecent {
		trace.DroppedTurns = append(trace.DroppedTurns, idsOf(turns[:len(turns)-maxRecent])...)
		turns = turns[len(turns)-maxRecent:]
	}
	var turnLines []string
	turnTok := 0
	kept := turns[:0]
	// Walk newest→oldest accumulating (keeps the most recent context).
	var acc []store.Episode
	accTok := 0
	for i := len(turns) - 1; i >= 0; i-- {
		e := turns[i]
		if in.ExcludeEpisodeIDs != nil && in.ExcludeEpisodeIDs[e.ID] {
			trace.DroppedTurns = append(trace.DroppedTurns, e.ID)
			continue
		}
		t := EstTokens(e.Content) + 4
		if accTok+t > remain && len(acc) > 0 {
			trace.DroppedTurns = append(trace.DroppedTurns, e.ID)
			continue
		}
		accTok += t
		acc = append([]store.Episode{e}, acc...)
	}
	kept = acc
	// v3.2 gap-aware rendering: prefix only when the gap is meaningful
	// (>30m or a day boundary); ≥24h gaps render as a divider. Keeps the
	// common case token-identical to before.
	for i, e := range kept {
		prefix := ""
		if i > 0 {
			prev := parseEpisodeTime(kept[i-1].CreatedAt)
			cur := parseEpisodeTime(e.CreatedAt)
			if !prev.IsZero() && !cur.IsZero() {
				prefix = gapPrefix(prev, cur)
			}
		}
		turnLines = append(turnLines, fmt.Sprintf("%s%s: %s", prefix, e.Role, e.Content))
	}
	sort.Slice(trace.DroppedTurns, func(i, j int) bool { return trace.DroppedTurns[i] < trace.DroppedTurns[j] })
	turnTok = accTok
	if len(turnLines) > 0 {
		sections = append(sections, TraceSection{Name: "recent_turns", Tokens: turnTok, Items: len(turnLines)})
	}

	trace.Sections = sections

	// Assemble user payload.
	var ub strings.Builder
	// Persistent clock (v3.2): always first, ~35 tokens. Recorded in trace.
	clockLine := buildClockLine(now, in.SessionStartedAt, kept)
	trace.Clock = clockLine
	ub.WriteString("[Clock]\n" + clockLine + "\n\n")
	if deviceText != "" {
		ub.WriteString("[Runtime/Device]\n" + deviceText + "\n\n")
	}
	if coreBlocksRendered != "" {
		ub.WriteString("[Core memory — pinned]\n" + coreBlocksRendered + "\n\n")
	}
	if len(graphLines) > 0 {
		ub.WriteString("[Memory graph — active facts]\n" + strings.Join(graphLines, "\n") + "\n\n")
	}
	if len(ragLines) > 0 {
		ub.WriteString("[Retrieved memory]\n" + strings.Join(ragLines, "\n") + "\n\n")
	}
	if len(crossLines) > 0 {
		ub.WriteString("[Cross-chat memory — earlier conversations]\n" + strings.Join(crossLines, "\n") + "\n\n")
	}
	if sumText != "" {
		ub.WriteString("[Rolling summary]\n" + sumText + "\n\n")
	}
	if len(turnLines) > 0 {
		ub.WriteString("[Conversation]\n" + strings.Join(turnLines, "\n"))
	}
	// Domain packs ride after retrieved data (instructions last). They are
	// part of the user payload, so the trace's section accounting remains
	// the honest record of what the turn budget carried.
	if packText := instruction.RenderPacks(packs); packText != "" {
		ub.WriteString("\n\n[Working knowledge for this turn]\n" + packText)
	}
	user = strings.TrimSpace(ub.String())
	_ = hits
	return sysText, user, trace, nil
}

// ---------- persistent clock helpers (v3.2) ----------

// parseEpisodeTime parses a stored episode timestamp (ts() format first,
// RFC3339 fallbacks for older rows/manually seeded fixtures).
func parseEpisodeTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, l := range []string{"2006-01-02T15:04:05Z", time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(l, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// relativeAge renders a past time as "3m ago" / "2h ago" / "2 days ago" /
// "just now". Future times (clock skew) render as "just now" — never negative.
func relativeAge(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		days := int(d.Hours() / 24)
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	}
}

// gapPrefix returns the compact time marker before a turn: "" for tight
// exchanges, "[Tue 01:05] " after >30m, "[— 2 days later —] " after ≥24h.
func gapPrefix(prev, cur time.Time) string {
	gap := cur.Sub(prev)
	if gap >= 24*time.Hour {
		days := int(gap.Hours() / 24)
		if days == 1 {
			return "[— 1 day later —] "
		}
		return fmt.Sprintf("[— %d days later —] ", days)
	}
	if gap > 30*time.Minute || prev.Day() != cur.Day() {
		return "[" + cur.Format("Mon 15:04") + "] "
	}
	return ""
}

// buildClockLine renders the one-line persistent-clock context:
//
//	Now: Tuesday 16 Dec 2026, 01:07. This chat started 12m ago. You last wrote 3m ago.
//	… Use the time naturally when it matters; don't recite it every message.
func buildClockLine(now, sessionStart time.Time, kept []store.Episode) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Now: %s, %02d:%02d.", now.Format("Monday 2 Jan 2006"), now.Hour(), now.Minute())
	start := sessionStart
	if start.IsZero() && len(kept) > 0 {
		start = parseEpisodeTime(kept[0].CreatedAt)
	}
	if !start.IsZero() {
		fmt.Fprintf(&b, " This chat started %s.", relativeAge(start, now))
	}
	// Last user turn (the reader's most recent move).
	for i := len(kept) - 1; i >= 0; i-- {
		if kept[i].Role == "user" {
			if t := parseEpisodeTime(kept[i].CreatedAt); !t.IsZero() {
				fmt.Fprintf(&b, " You last wrote %s.", relativeAge(t, now))
			}
			break
		}
	}
	b.WriteString(" Use the time naturally when it matters (e.g. “still up at 1am?”); don't recite it every message.")
	return b.String()
}

func idsOf(eps []store.Episode) []int64 {
	out := make([]int64, len(eps))
	for i, e := range eps {
		out[i] = e.ID
	}
	return out
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func truncateToTokens(s string, tok int) string {
	if EstimateTokensImpl(s) <= tok {
		return s
	}
	maxRunes := tok * 4
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return s
}

// EstimateTokensImpl is referenced by truncateToTokens (kept tiny for tests).
func EstimateTokensImpl(s string) int { return EstTokens(s) }
