// Eco Sentinel API (v3.2): state, mode toggle, manual catch-up.
//
// The controller (internal/agent.EcoController) computes state from honest
// inputs: device snapshot (battery/charging/thermal — may be unknown under
// PRoot) + newest episode timestamp (idle). Settings key "eco_mode" stores
// auto|always_on|quiet exactly like energy_policy.
package api

import (
	"context"
	"log"
	"net/http"
	"time"

	"cognos/internal/agent"
)

const ecoModeSetting = "eco_mode"

// ecoSample builds a fresh telemetry sample for the controller.
// Fresh wrapper signals (v3.3) override the PRoot/sysfs readings; stale
// ones are ignored entirely (honest-unknown beats guessed).
func (s *Server) ecoSample() agent.EcoInputs {
	snap := s.Device.Snapshot(context.Background(), s.Cfg.DataDir)
	last, _ := s.DB.LatestEpisodeAt()
	in := agent.EcoInputs{
		BatteryPct:   snap.BatteryPct,
		BatteryKnown: snap.BatteryKnown,
		Charging:     snap.Charging,
		ThermalC:     snap.ThermalMaxC,
		HasThermal:   snap.HasThermal,
		LastActivity: last,
		Now:          time.Now(),
		QuietActive:  s.quietHoursActive(),
	}
	if sig, fresh := s.deviceSample(); fresh {
		in.ScreenOn = sig.ScreenOn
		in.ScreenKnown = true
		in.ScreenAt = sig.UpdatedAt
		in.Charging = sig.Charging
		if sig.BatteryPct >= 0 {
			in.BatteryPct = sig.BatteryPct
			in.BatteryKnown = true
		}
		in.SignalsOK = true
	}
	return in
}

// newEcoController wires the controller into the server (called from
// NewServer after Scheduler/EnergyFn exist).
func (s *Server) newEcoController() *agent.EcoController {
	eco := agent.NewEcoController()
	if v, ok := s.DB.GetSetting(ecoModeSetting); ok {
		eco.SetMode(v)
	}
	eco.Sample = s.ecoSample
	eco.DeferredJobsFn = func() int64 { n, _ := s.DB.DeferredJobCount(); return n }
	eco.PendingEpisodesFn = func() int64 { n, _ := s.DB.PendingEpisodeCount(); return n }
	eco.PendingChargingFn = func() int64 { n, _ := s.DB.PendingChargingTaskCount(); return n }
	eco.GateFn = func() bool { return !eco.IsSentinel() }
	eco.OnCatchUp = func(ctx context.Context) { s.ecoCatchUpSweep(ctx) }
	eco.OnChargingTasks = func(ctx context.Context) { s.runChargingTasks(ctx) }
	// Cronos Stage 7: deep sleep unloads the local model after 10m without
	// AI work. Active = agent runs in flight or downloads running.
	eco.AIActiveFn = func() bool {
		if s.Agent != nil && s.Agent.ActiveRunCount() > 0 {
			return true
		}
		if s.DL != nil {
			for _, j := range s.DL.Jobs() {
				if j.Status == "running" || j.Status == "queued" {
					return true
				}
			}
		}
		return false
	}
	eco.ModelLoadedFn = func() bool {
		s.localMu.Lock()
		defer s.localMu.Unlock()
		return s.localProcID > 0
	}
	eco.OnDeepSleep = func(ctx context.Context) {
		s.stopLocalServer()
		log.Printf("eco: deep sleep — local model unloaded (10m without AI work)")
	}
	eco.OnWake = func(ctx context.Context) {
		log.Printf("eco: wake from deep sleep")
	}
	return eco
}

// ecoCatchUpSweep flushes deferred consolidation (bounded) then backfills.
// Runs on sentinel→active transitions and manual catch-up. Never blocks the
// caller for long: bounded sessions, background-friendly errors are logged.
func (s *Server) ecoCatchUpSweep(ctx context.Context) {
	log.Printf("eco: catch-up sweep starting")
	sessions, err := s.DB.SessionsWithPending(50)
	if err != nil {
		log.Printf("eco catch-up: sessions lookup: %v", err)
		return
	}
	n := 0
	for _, sid := range sessions {
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		if _, err := s.Mem.ConsolidateSession(c, sid); err == nil {
			n++
		}
		cancel()
	}
	if _, err := s.Mem.BackfillEpisodes(500); err != nil {
		log.Printf("eco catch-up: backfill: %v", err)
	}
	log.Printf("eco: catch-up sweep done (%d sessions flushed)", n)
	// Deferred jobs fire on their rescheduled times (scheduler tick handles).
}

// ecoHandler: GET status, POST {mode} set, POST {catch_up:true} manual sweep.
func (s *Server) ecoHandler(w http.ResponseWriter, r *http.Request) {
	if s.Eco == nil {
		writeErr(w, 500, "eco_unavailable", "eco controller not wired")
		return
	}
	switch r.Method {
	case "GET":
		st := s.Eco.Tick(r.Context())
		writeJSON(w, 200, st)
	case "POST":
		var body struct {
			Mode    string `json:"mode"`
			CatchUp bool   `json:"catch_up"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		if body.CatchUp {
			st := s.Eco.RunCatchUpNow(r.Context())
			s.audit("eco_catch_up", map[string]any{"state": st.State})
			writeJSON(w, 200, st)
			return
		}
		if body.Mode != "" {
			switch body.Mode {
			case agent.EcoAuto, agent.EcoAlwaysOn, agent.EcoQuiet:
			default:
				writeErr(w, 400, "bad_mode", "mode must be auto|always_on|quiet")
				return
			}
			s.Eco.SetMode(body.Mode)
			_ = s.DB.SetSetting(ecoModeSetting, body.Mode)
			s.audit("eco_mode_set", map[string]any{"mode": body.Mode})
		}
		writeJSON(w, 200, s.Eco.Tick(r.Context()))
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}
