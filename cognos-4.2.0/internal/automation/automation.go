// Package automation implements the trigger→action rule engine: cron/interval
// schedules, domain events (ingest/fact/download/process/chat), telemetry
// thresholds, and startup hooks — each firing an action (agent goal, shell,
// notify, ingest, consolidate, decay, webhook). Fires are logged; failures
// surface in the rule row + fire log + a notification. Nothing fires silently.
package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"cognos/internal/agent"
	"cognos/internal/device"
	"cognos/internal/store"
)

func environ() []string { return os.Environ() }

// Host is the environment the engine needs from the API server. Kept as an
// interface so tests can fake it and the API layer wires the real one.
type Host interface {
	RunAgentGoal(ctx context.Context, goal, source string) (string, error)
	RunShell(ctx context.Context, cmd string) (string, error)
	IngestURL(ctx context.Context, url string) (int, error)
	Consolidate(ctx context.Context) error
	DecayPass(ctx context.Context) error
	ReembedPass(ctx context.Context) error
	WatchSweep(ctx context.Context) (int, error)
	Telemetry(ctx context.Context) device.TelemetrySnapshot
	Notify(title, body, kind string) // inbox + push fan-out (wired by API)
}

// Event is a domain event automations can trigger on.
type Event struct {
	Kind   string         `json:"kind"` // ingest_done|fact_learned|download_done|process_exit|chat_turn|run_done
	Detail map[string]any `json:"detail,omitempty"`
}

// Engine evaluates rules.
type Engine struct {
	DB   *store.DB
	Host Host

	mu sync.Mutex
	// lastTelemetryFire prevents threshold rules from spamming on every tick.
	lastTelemetryFire map[int64]time.Time
}

// New creates an engine.
func New(db *store.DB, h Host) *Engine {
	return &Engine{DB: db, Host: h, lastTelemetryFire: map[int64]time.Time{}}
}

// Notify is a convenience used by other packages via the Host wiring.
func (e *Engine) Notify(title, body, kind string) {
	if e.Host != nil {
		e.Host.Notify(title, body, kind)
	}
}

// FireEvent evaluates event-triggered rules for one domain event.
func (e *Engine) FireEvent(ctx context.Context, ev Event) {
	rules, err := e.DB.ListAutomations()
	if err != nil {
		return
	}
	for _, r := range rules {
		if !r.Enabled || r.TriggerKind != "event" {
			continue
		}
		if !eventMatches(r.TriggerExpr, ev) {
			continue
		}
		e.fire(ctx, r, fmt.Sprintf("event %s", ev.Kind))
	}
}

// Tick is called from the scheduler loop: interval/cron rules that are due +
// telemetry-threshold rules.
func (e *Engine) Tick(ctx context.Context) {
	rules, err := e.DB.ListAutomations()
	if err != nil {
		return
	}
	now := time.Now()
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		switch r.TriggerKind {
		case "interval", "cron":
			if r.NextFireAt.IsZero() || !r.NextFireAt.After(now) {
				e.fire(ctx, r, "schedule")
			}
		case "telemetry":
			e.checkTelemetry(ctx, r, now)
		}
	}
}

// FireStartup fires all enabled startup rules (called once at boot).
func (e *Engine) FireStartup(ctx context.Context) {
	rules, err := e.DB.ListAutomations()
	if err != nil {
		return
	}
	for _, r := range rules {
		if r.Enabled && r.TriggerKind == "startup" {
			e.fire(ctx, r, "startup")
		}
	}
}

func eventMatches(expr string, ev Event) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" || expr == "*" {
		return true
	}
	for _, part := range strings.Split(expr, ",") {
		if strings.TrimSpace(part) == ev.Kind {
			return true
		}
	}
	return false
}

// fire executes one rule's action, records the outcome, emits an event.
func (e *Engine) fire(ctx context.Context, r store.Automation, why string) {
	start := time.Now()
	detail, err := e.runAction(ctx, r)
	status := "ok"
	errStr := ""
	if err != nil {
		status = "error"
		errStr = err.Error()
	}
	next := nextFire(r, start)
	_ = e.DB.MarkAutomationFired(r.ID, next, status, errStr)
	_ = e.DB.RecordAutomationFire(r.ID, status, truncate(fmt.Sprintf("%s: %s", why, detail), 1000))
	agent.Emit(agent.Event{Kind: "automation_fired", JobID: r.Name, Status: status, Error: errStr, At: start})
	if err != nil && e.Host != nil {
		e.Host.Notify("Automation failed: "+r.Name, errStr, "error")
	}
}

func nextFire(r store.Automation, from time.Time) time.Time {
	switch r.TriggerKind {
	case "interval":
		return agent.NextRun("interval", r.TriggerExpr, from)
	case "cron":
		return agent.NextRun("cron", r.TriggerExpr, from)
	default:
		return from.Add(24 * time.Hour)
	}
}

type actionPayload struct {
	Goal    string `json:"goal,omitempty"`
	Command string `json:"command,omitempty"`
	URL     string `json:"url,omitempty"`
	Title   string `json:"title,omitempty"`
	Body    string `json:"body,omitempty"`
	Topic   string `json:"topic,omitempty"`
}

func (e *Engine) runAction(ctx context.Context, r store.Automation) (string, error) {
	var p actionPayload
	_ = json.Unmarshal([]byte(r.ActionPayload), &p)
	switch r.Action {
	case "agent_goal":
		if strings.TrimSpace(p.Goal) == "" {
			return "", fmt.Errorf("agent_goal requires payload.goal")
		}
		id, err := e.Host.RunAgentGoal(ctx, p.Goal, "automation")
		if err != nil {
			return "", err
		}
		return "run " + id + " started", nil
	case "shell":
		if strings.TrimSpace(p.Command) == "" {
			return "", fmt.Errorf("shell requires payload.command")
		}
		out, err := e.Host.RunShell(ctx, p.Command)
		return truncate(out, 500), err
	case "notify":
		title := p.Title
		if title == "" {
			title = r.Name
		}
		e.Host.Notify(title, p.Body, "automation")
		return "notified", nil
	case "ingest_url":
		if p.URL == "" {
			return "", fmt.Errorf("ingest_url requires payload.url")
		}
		n, err := e.Host.IngestURL(ctx, p.URL)
		return fmt.Sprintf("ingested %d chunks from %s", n, p.URL), err
	case "consolidate":
		return "consolidated", e.Host.Consolidate(ctx)
	case "decay_pass":
		return "decay pass done", e.Host.DecayPass(ctx)
	case "reembed_pass":
		return "reembed pass done", e.Host.ReembedPass(ctx)
	case "watch_sweep":
		n, err := e.Host.WatchSweep(ctx)
		return fmt.Sprintf("watch sweep ingested %d files", n), err
	case "webhook":
		if p.URL == "" {
			return "", fmt.Errorf("webhook requires payload.url")
		}
		return postWebhook(ctx, p.URL, map[string]any{
			"automation": r.Name, "action": r.Action, "at": time.Now().UTC().Format(time.RFC3339),
			"payload": json.RawMessage(r.ActionPayload),
		})
	default:
		return "", fmt.Errorf("unknown action %q", r.Action)
	}
}

func postWebhook(ctx context.Context, url string, body any) (string, error) {
	b, _ := json.Marshal(body)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("webhook %s: %s", url, resp.Status)
	}
	return fmt.Sprintf("webhook %s → %s", url, resp.Status), nil
}

// checkTelemetry evaluates "thermal>=70", "mem_avail_mb<500", "disk_free_gb<5".
func (e *Engine) checkTelemetry(ctx context.Context, r store.Automation, now time.Time) {
	e.mu.Lock()
	last := e.lastTelemetryFire[r.ID]
	e.mu.Unlock()
	if now.Sub(last) < 5*time.Minute {
		return // cooldown: thresholds are levels, not edges
	}
	snap := e.Host.Telemetry(ctx)
	metric, op, thresh, ok := parseThreshold(r.TriggerExpr)
	if !ok {
		return
	}
	var val float64
	switch metric {
	case "thermal":
		val = snap.ThermalMaxC
	case "mem_avail_mb":
		val = float64(snap.MemAvailMB)
	case "disk_free_gb":
		val = float64(snap.StorageFree) / 1e9
	default:
		return
	}
	fired := (op == ">=" && val >= thresh) || (op == "<=" && val <= thresh) || (op == ">" && val > thresh) || (op == "<" && val < thresh)
	if fired {
		e.mu.Lock()
		e.lastTelemetryFire[r.ID] = now
		e.mu.Unlock()
		e.fire(ctx, r, fmt.Sprintf("telemetry %s %s %g (now %g)", metric, op, thresh, val))
	}
}

func parseThreshold(expr string) (metric, op string, thresh float64, ok bool) {
	expr = strings.TrimSpace(expr)
	for _, o := range []string{">=", "<=", ">", "<"} {
		if i := strings.Index(expr, o); i > 0 {
			v, err := strconv.ParseFloat(strings.TrimSpace(expr[i+len(o):]), 64)
			if err != nil {
				return "", "", 0, false
			}
			return strings.TrimSpace(expr[:i]), o, v, true
		}
	}
	return "", "", 0, false
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---------- push fan-out (ntfy + webhook) ----------

// Push sends a notification to the configured push channels (settings):
// ntfy_topic (https://ntfy.sh/<topic>), webhook_url (generic POST).
// Returns a human-readable summary; empty when nothing configured.
func Push(ctx context.Context, db *store.DB, title, body, kind string) string {
	var parts []string
	if topic, ok := db.GetSetting("ntfy_topic"); ok && strings.Trim(strings.TrimSpace(topic), `"`) != "" {
		topic = strings.Trim(strings.TrimSpace(topic), `"`)
		if detail, err := postJSON(ctx, "https://ntfy.sh/"+topic, map[string]any{
			"topic": topic, "title": title, "message": body, "tags": []string{"cognos"},
		}); err == nil {
			parts = append(parts, "ntfy: "+detail)
		} else {
			parts = append(parts, "ntfy failed: "+err.Error())
		}
	}
	if hook, ok := db.GetSetting("webhook_url"); ok && strings.Trim(strings.TrimSpace(hook), `"`) != "" {
		hook = strings.Trim(strings.TrimSpace(hook), `"`)
		if detail, err := postJSON(ctx, hook, map[string]any{
			"source": "cognos", "title": title, "body": body, "kind": kind,
			"at": time.Now().UTC().Format(time.RFC3339),
		}); err == nil {
			parts = append(parts, "webhook: "+detail)
		} else {
			parts = append(parts, "webhook failed: "+err.Error())
		}
	}
	return strings.Join(parts, "; ")
}

func postJSON(ctx context.Context, url string, body any) (string, error) {
	b, _ := json.Marshal(body)
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp.Status, nil
}

// MorningBriefing composes an honest briefing from real data: overnight facts
// (relations created in the last 24h), device snapshot, pending jobs. When an
// agent goal writer is supplied it is used; otherwise the extractive template
// is returned (labelled, never fake-prose).
func MorningBriefing(ctx context.Context, db *store.DB, snap device.TelemetrySnapshot) string {
	return BriefingWithHeading(ctx, db, snap, "☀ cognos morning briefing", "Known facts (top salience):")
}

// BriefingWithHeading is the v3.8 digest composer shared by the
// morning and evening templates. Extractive receipts only: facts,
// digest/break nudges from the last 24h, unread count, failing jobs,
// jobs due in the next 24h (never a dump of every enabled job), and
// quiet-held nudges released recently. An optional summarizer hook
// (wired by the api layer) may append a clearly-labelled model
// summary under the receipts; nil hook ⇒ receipts only.
func BriefingWithHeading(ctx context.Context, db *store.DB, snap device.TelemetrySnapshot, heading, factsTitle string) string {
	if heading == "" {
		heading = "☀ cognos morning briefing"
	}
	if factsTitle == "" {
		factsTitle = "Known facts (top salience):"
	}
	var b strings.Builder
	b.WriteString(heading + "\n")
	now := time.Now()
	since24 := now.Add(-24 * time.Hour)
	// Recent relations (facts learned) — real rows only.
	rels, err := db.ActiveRelationsFiltered("", "", 8)
	if err == nil && len(rels) > 0 {
		fmt.Fprintf(&b, "\n%s\n", factsTitle)
		for _, r := range rels {
			fmt.Fprintf(&b, "• %s %s %s\n", r.Subject, r.Predicate, r.Object)
		}
	} else {
		b.WriteString("\nNo facts learned yet — chat or ingest something and I'll remember it.\n")
	}
	// v3.8 nudges (last 24h, digest/break bands; quiet rows release
	// after their deliver_after, then count as released below).
	nudges, _ := db.ListMemoryNudgesBands([]string{"digest", "break", "now"}, since24, 5)
	if len(nudges) > 0 {
		b.WriteString("\nRelated nudges:\n")
		for _, n := range nudges {
			fmt.Fprintf(&b, "• %s — %s\n", briefCap(n.Title, 80), briefCap(n.Reason, 160))
		}
	}
	quietRows, _ := db.ListMemoryNudgesBands([]string{"quiet"}, since24, 500)
	released := 0
	for _, n := range quietRows {
		if !n.DeliverAfter.IsZero() && !n.DeliverAfter.After(now) {
			released++
		}
	}
	if unread, uerr := db.UnreadNotificationCount(); uerr == nil && unread > 0 {
		fmt.Fprintf(&b, "\nInbox: %d unread.\n", unread)
	}
	if jobs, err := db.ListJobs(); err == nil {
		failing := []string{}
		dueSoon := []string{}
		for _, j := range jobs {
			if j.LastStatus == "error" || j.LastStatus == "failed" {
				if j.LastError != "" {
					failing = append(failing, fmt.Sprintf("%s (%s)", j.Name, briefCap(j.LastError, 80)))
				} else {
					failing = append(failing, j.Name)
				}
			}
			if j.Enabled && !j.NextRunAt.IsZero() && j.NextRunAt.After(now) && !j.NextRunAt.After(now.Add(24*time.Hour)) {
				dueSoon = append(dueSoon, j.Name)
			}
		}
		if len(failing) > 0 {
			fmt.Fprintf(&b, "\nFailing jobs: %s\n", strings.Join(failing, ", "))
		}
		if len(dueSoon) > 0 {
			fmt.Fprintf(&b, "Due in next 24h: %s\n", strings.Join(dueSoon, ", "))
		}
	}
	if released > 0 {
		fmt.Fprintf(&b, "\nQuiet-held nudges released: %d\n", released)
	}
	fmt.Fprintf(&b, "\nDevice: thermal %.1f°C · RAM avail %d MB · battery %s · disk free %d GB\n",
		snap.ThermalMaxC, snap.MemAvailMB, batteryText(snap), snap.StorageFree/1_000_000_000)
	return b.String()
}

func briefCap(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func batteryText(snap device.TelemetrySnapshot) string {
	if !snap.BatteryKnown {
		return "unknown (hidden by sandbox)"
	}
	return fmt.Sprintf("%d%%", snap.BatteryPct)
}

// ShellRunner is the default shell action executor (scrubbed env via exec).
func ShellRunner(ctx context.Context, cmd string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	c := exec.CommandContext(cctx, "/bin/sh", "-c", cmd)
	c.Env = scrubEnvList()
	out, err := c.CombinedOutput()
	s := string(out)
	if len(s) > 8192 {
		s = s[:8192]
	}
	if err != nil {
		return s, fmt.Errorf("%v", err)
	}
	return s, nil
}

func scrubEnvList() []string {
	var out []string
	for _, e := range environ() {
		k := e
		if i := strings.IndexByte(e, '='); i >= 0 {
			k = e[:i]
		}
		up := strings.ToUpper(k)
		if strings.Contains(up, "API_KEY") || strings.Contains(up, "TOKEN") || strings.Contains(up, "SECRET") || up == "COGNOS_TOKEN" {
			continue
		}
		out = append(out, e)
	}
	return out
}
