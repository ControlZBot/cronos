package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ---------- Eco Sentinel (v3.2) ----------
//
// Three states on top of the EnergyPolicy gate:
//
//	active    — you're here (recent activity) or Always-on: everything runs
//	sentinel  — background quiet: cheap listeners only; cold tools denied,
//	            consolidation paused, medium/heavy scheduled work deferred
//	catch-up  — transient sweep when leaving sentinel (charging/active/manual):
//	            deferred consolidation flushed, backfill run, jobs unblocked
//
// Mode setting (auto | always_on | quiet) is stored by the API layer in
// settings; this type only computes state from honest inputs: battery/charging
// (device bridge — may be unknown under PRoot), thermal, and lastActivity
// (newest episode timestamp — survives restart, no fabricated screen state).
//
// Auto rules (in priority order):
//   - mode always_on ⇒ active; mode quiet ⇒ sentinel (manual wins over all)
//   - charging ⇒ active (plug-power ⇒ catch-up conditions met)
//   - battery known && < 20% ⇒ sentinel immediately
//   - discharging && idle ≥ 15m ⇒ sentinel
//   - EnergyPolicy.allowsHeavy false (thermal cap / quiet hours / policy
//     battery floor) ⇒ sentinel
//   - otherwise active

const (
	EcoAuto     = "auto"
	EcoAlwaysOn = "always_on"
	EcoQuiet    = "quiet"
	EcoActive   = "active"
	EcoSentinel = "sentinel"
	EcoCatchUp  = "catching_up"
)

// EcoInputs is one telemetry sample for state computation.
type EcoInputs struct {
	BatteryPct   int
	BatteryKnown bool
	Charging     bool
	ThermalC     float64
	HasThermal   bool
	LastActivity time.Time // zero ⇒ unknown (fresh install)
	Now          time.Time
	// Wrapper signals (v3.3) — only set when FRESH (≤5m). ScreenKnown
	// distinguishes "screen off" from "no reading".
	ScreenOn    bool
	ScreenKnown bool
	ScreenAt    time.Time // when the screen last changed state
	SignalsOK   bool      // wrapper signals present+fresh
	// QuietHours (v3.6): owner window is active now (auto mode only;
	// manual modes always win over it).
	QuietActive bool
}

// EcoStatus is the public snapshot (API + UI).
type EcoStatus struct {
	Mode            string   `json:"mode"`
	State           string   `json:"state"` // active|sentinel|catching_up
	Reasons         []string `json:"reasons"`
	BatteryPct      int      `json:"battery_pct"`
	BatteryKnown    bool     `json:"battery_known"`
	Charging        bool     `json:"charging"`
	IdleMin         float64  `json:"idle_min"`
	DeferredJobs    int64    `json:"deferred_jobs"`
	PendingEpisodes int64    `json:"pending_episodes"`
	PendingCharging int64    `json:"pending_charging_tasks,omitempty"`
	LastCatchUpAt   string   `json:"last_catch_up_at,omitempty"`
	ConsolidationOK bool     `json:"consolidation_running"`
	HotTools        []string `json:"hot_tools"`
	ColdTools       []string `json:"cold_tools"`
	// Signals (v3.3): wrapper-pushed device state driving the decision.
	Signals EcoSignals `json:"signals"`
}

// EcoSignals mirrors the wrapper reading as seen by eco.
type EcoSignals struct {
	Present   bool      `json:"present"` // any stored reading
	Fresh     bool      `json:"fresh"`   // within the freshness window
	ScreenOn  bool      `json:"screen_on"`
	ScreenAge string    `json:"screen_age,omitempty"` // e.g. "12m"
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

const (
	ecoIdleSentinelAfter = 15 * time.Minute
	ecoBatteryFloor      = 20
)

// EcoController holds the mode + last-known state and fans out hooks.
type EcoController struct {
	mu        sync.Mutex
	mode      string
	state     string
	reasons   []string
	lastCatch time.Time
	// Sample telemetry from the device bridge (wired by the API layer).
	Sample func() EcoInputs
	// Counters (wired by the API layer; nil ⇒ zeros).
	DeferredJobsFn    func() int64
	PendingEpisodesFn func() int64
	// GateFn reports whether consolidation may run (false in sentinel).
	GateFn func() bool
	// OnCatchUp runs the sweep (consolidation flush + backfill). Called on
	// sentinel→non-sentinel transitions and on manual catch-up requests.
	OnCatchUp func(ctx context.Context)
	// OnChargingTasks runs when catch-up starts (charging-pending tasks).
	OnChargingTasks func(ctx context.Context)
	// PendingChargingFn counts tasks waiting for plug-in.
	PendingChargingFn func() int64
}

// NewEcoController returns a controller in Auto mode.
func NewEcoController() *EcoController {
	return &EcoController{mode: EcoAuto, state: EcoActive}
}

// Mode returns the configured mode.
func (e *EcoController) Mode() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mode
}

// SetMode sets the mode (auto|always_on|quiet); invalid values are ignored.
func (e *EcoController) SetMode(m string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch m {
	case EcoAuto, EcoAlwaysOn, EcoQuiet:
		e.mode = m
	}
}

// evaluate computes whether the brain should be in sentinel right now and
// why. Policy (thermal/quiet-hours/floor) is folded in by the caller via
// EnergyPolicy.allowsHeavy — see AllowHeavy.
func (e *EcoController) evaluate(in EcoInputs) (sentinel bool, reasons []string) {
	mode := e.Mode()
	switch mode {
	case EcoAlwaysOn:
		return false, []string{"mode=always_on"}
	case EcoQuiet:
		return true, []string{"mode=quiet"}
	}
	// auto
	// v3.6 quiet hours: inside the owner window ⇒ sentinel. Manual
	// modes above already returned, so always_on is never overridden;
	// charging below cannot rescue quiet hours (the point of the window).
	if in.QuietActive {
		return true, []string{"quiet_hours"}
	}
	if in.Charging {
		return false, []string{"charging"}
	}
	if in.BatteryKnown && in.BatteryPct >= 0 && in.BatteryPct < ecoBatteryFloor {
		return true, []string{fmt.Sprintf("battery %d%% < %d%% floor", in.BatteryPct, ecoBatteryFloor)}
	}
	// v3.3 wrapper signals (fresh only — the sampler zeroes them when stale):
	// screen on ⇒ user is here; screen off ⇒ idle clock runs from the
	// screen-off moment, whichever is later than the last chat activity.
	if in.SignalsOK && in.ScreenKnown {
		if in.ScreenOn {
			return false, []string{"screen on"}
		}
		if !in.ScreenAt.IsZero() && in.Now.Sub(in.ScreenAt) >= ecoIdleSentinelAfter {
			return true, []string{fmt.Sprintf("screen off %s", roundDuration(in.Now.Sub(in.ScreenAt)))}
		}
		// Screen just went off: fall through to the chat-idle rule below
		// (which may still fire if the user also stopped chatting).
	}
	if !in.LastActivity.IsZero() {
		idle := in.Now.Sub(in.LastActivity)
		if idle >= ecoIdleSentinelAfter {
			return true, []string{fmt.Sprintf("idle %s (discharging)", roundDuration(idle))}
		}
	}
	return false, nil
}

func roundDuration(d time.Duration) string {
	if d < time.Minute {
		return "<1m"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%.1fh", d.Hours())
}

// Tick recomputes state from a fresh sample and fires catch-up hooks on a
// sentinel→active transition. Safe to call every scheduler tick; cheap.
func (e *EcoController) Tick(ctx context.Context) EcoStatus {
	var in EcoInputs
	if e.Sample != nil {
		in = e.Sample()
	}
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	sentinel, reasons := e.evaluate(in)

	e.mu.Lock()
	prev := e.state
	if sentinel {
		e.state = EcoSentinel
	} else if prev == EcoSentinel {
		e.state = EcoCatchUp
		e.lastCatch = time.Now()
	} else {
		e.state = EcoActive
	}
	e.reasons = reasons
	e.mu.Unlock()

	if prev == EcoSentinel && !sentinel {
		if e.OnChargingTasks != nil {
			e.OnChargingTasks(ctx)
		}
		if e.OnCatchUp != nil {
			e.OnCatchUp(ctx)
		}
		e.mu.Lock()
		e.state = EcoActive
		e.mu.Unlock()
	}
	return e.Status(in)
}

// Status snapshots current state (+ fresh counters). Pure read; does not
// recompute transitions (Tick does).
func (e *EcoController) Status(in EcoInputs) EcoStatus {
	e.mu.Lock()
	mode, state, reasons := e.mode, e.state, append([]string(nil), e.reasons...)
	lastCatch := e.lastCatch
	e.mu.Unlock()
	if in.Now.IsZero() && e.Sample != nil {
		in = e.Sample()
	}
	st := EcoStatus{
		Mode:            mode,
		State:           state,
		Reasons:         reasons,
		BatteryPct:      in.BatteryPct,
		BatteryKnown:    in.BatteryKnown,
		Charging:        in.Charging,
		ConsolidationOK: true,
		HotTools:        hotToolNames(),
		ColdTools:       nil,
	}
	if !in.LastActivity.IsZero() && !in.Now.IsZero() {
		st.IdleMin = in.Now.Sub(in.LastActivity).Minutes()
	}
	if !lastCatch.IsZero() {
		st.LastCatchUpAt = lastCatch.Format(time.RFC3339)
	}
	if e.DeferredJobsFn != nil {
		st.DeferredJobs = e.DeferredJobsFn()
	}
	if e.PendingEpisodesFn != nil {
		st.PendingEpisodes = e.PendingEpisodesFn()
	}
	if e.PendingChargingFn != nil {
		st.PendingCharging = e.PendingChargingFn()
	}
	if e.GateFn != nil {
		st.ConsolidationOK = e.GateFn()
	}
	st.Signals = EcoSignals{
		Present:  in.ScreenKnown || !in.ScreenAt.IsZero(),
		Fresh:    in.SignalsOK,
		ScreenOn: in.ScreenOn,
	}
	if !in.ScreenAt.IsZero() {
		st.Signals.UpdatedAt = in.ScreenAt
		st.Signals.ScreenAge = roundDuration(in.Now.Sub(in.ScreenAt))
	}
	return st
}

// IsSentinel reports whether the brain is currently in sentinel (cheap read
// for hot paths: tool gate, consolidation loop). Recomputes from a fresh
// sample when Sample is wired so decisions are never stale by more than
// one call — the sample is two sysfs reads + one SQL MAX, all cheap.
func (e *EcoController) IsSentinel() bool {
	if e.Sample != nil {
		in := e.Sample()
		if in.Now.IsZero() {
			in.Now = time.Now()
		}
		sentinel, reasons := e.evaluate(in)
		e.mu.Lock()
		e.reasons = reasons
		if sentinel {
			e.state = EcoSentinel
		} else if e.state == EcoSentinel {
			e.state = EcoActive
		}
		e.mu.Unlock()
		return sentinel
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state == EcoSentinel
}

// ConsolidationAllowed is the writer-queue gate: false in sentinel.
func (e *EcoController) ConsolidationAllowed() bool {
	return !e.IsSentinel()
}

// RunCatchUpNow performs the sweep on demand (UI button / manual): flushes
// pending consolidation via the hook and runs charging-pending tasks.
func (e *EcoController) RunCatchUpNow(ctx context.Context) EcoStatus {
	e.mu.Lock()
	e.state = EcoCatchUp
	e.lastCatch = time.Now()
	e.mu.Unlock()
	if e.OnChargingTasks != nil {
		e.OnChargingTasks(ctx)
	}
	if e.OnCatchUp != nil {
		e.OnCatchUp(ctx)
	}
	e.mu.Lock()
	if e.state == EcoCatchUp {
		e.state = EcoActive
	}
	e.mu.Unlock()
	return e.Status(EcoInputs{})
}

// ---------- tool cost tiers ----------

// hotTools are in-daemon, ~ms, no model needed — allowed in sentinel.
var hotTools = map[string]bool{
	"memory_search":        true,
	"graph_list":           true,
	"graph_upsert":         true,
	"device_info":          true,
	"process_list":         true,
	"task_note":            true,
	"ingest_text":          true,
	"calendar_list":        true,
	"calendar_create":      true,
	"contacts_search":      true,
	"notification_history": true,
	"notification_send":    true,
	"today_brief":          true,
	// v4 additions (cheap, in-daemon):
	"file_read":       true,
	"file_list":       true,
	"file_write":      true,
	"memory_write":    true,
	"memory_forget":   true,
	"notify_send":     true,
	"schedule_create": true,
}

// CostTierFor classifies a tool: "hot" (cheap, sentinel-safe) or "cold"
// (heavy — shell/Linux/forged/MCP/skills/downloads/inference). Unknown and
// dynamic tools are cold by default: when in doubt, defer.
func CostTierFor(name string) string {
	if hotTools[name] {
		return "hot"
	}
	return "cold"
}

func hotToolNames() []string {
	out := make([]string, 0, len(hotTools))
	for n := range hotTools {
		out = append(out, n)
	}
	// deterministic order for UI/tests
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// TierHint returns the planner-visible tier suffix for a tool description.
func TierHint(name string) string {
	return " [" + CostTierFor(name) + "]"
}

// ---------- scheduler tiers (v3.2 extension of the energy gate) ----------

// mediumActions run network pulls (ingest-ish) — deferred in sentinel
// alongside heavy ones; cheap actions (notify/webhook/digest) always run.
var mediumActions = map[string]bool{
	"watch_sweep": true, "rss_sweep": true, "ingest_url": true,
}

// ActionTier classifies a scheduled action for the eco gate.
func ActionTier(action string) string {
	switch {
	case heavyActions[action]:
		return "heavy"
	case mediumActions[action]:
		return "medium"
	default:
		return "cheap"
	}
}

// SentinelDenial is the honest result when a cold tool is denied in
// sentinel: the run is recorded (never silent) and the task is expected to
// be retried at catch-up (the agent planner sees the refusal text).
func SentinelDenial(name string) string {
	return fmt.Sprintf("eco sentinel: tool %q is cold-tier and deferred while the brain is quiet — it will run at catch-up (plug in, open a chat, or tap “Run catch-up now”). Hot tools (memory, calendar, contacts, notify) still work.", name)
}

// SentinelBlocked reports whether a tool call must be denied right now.
func (t *Tools) SentinelBlocked(name string) bool {
	if t.Eco == nil {
		return false
	}
	if CostTierFor(name) != "cold" {
		return false
	}
	return t.Eco.IsSentinel()
}

var _ = strings.TrimSpace
