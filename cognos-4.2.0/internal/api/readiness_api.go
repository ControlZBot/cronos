// Readiness + diagnostics (v3.4): truthful setup state and a redacted,
// shareable bug-report snapshot.
//
// /readiness reports each subsystem independently with one of:
//
//	ok            — configured and currently usable
//	degraded      — configured but something is off/stale right now
//	unknown       — cannot tell from here (e.g. bridge never seen)
//	not_configured— nothing set up yet; `next` says what to do
//
// /diagnostics is an allow-list snapshot: versions, counts, statuses and
// timestamps only. It never includes tokens, provider keys, raw message or
// notification text, or filesystem paths beyond a coarse environment kind.
package api

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"time"

	"cognos/internal/agent"
	"cognos/internal/download"
	"cognos/internal/infer"
	"cognos/internal/version"
)

type readinessItem struct {
	ID      string `json:"id"`
	Status  string `json:"status"` // ok|degraded|unknown|not_configured
	Summary string `json:"summary"`
	Next    string `json:"next,omitempty"`
	Detail  any    `json:"detail,omitempty"`
}

// readiness builds the component report from honest local state only.
func (s *Server) readiness() map[string]any {
	now := time.Now()
	items := []readinessItem{}

	// --- daemon / database -------------------------------------------------
	dbOK := s.DB != nil && s.DB.SQL().Ping() == nil
	if dbOK {
		items = append(items, readinessItem{ID: "daemon", Status: "ok",
			Summary: "Daemon and vault database are responding."})
	} else {
		items = append(items, readinessItem{ID: "daemon", Status: "degraded",
			Summary: "Vault database did not answer a ping.",
			Next:    "Restart cognos; if it persists, copy diagnostics and report it."})
	}

	// --- inference providers ----------------------------------------------
	providers, _ := s.DB.ListProviders()
	chatProviders := 0
	embeddingProviders := 0
	enabledChat := []storeProviderLite{}
	for _, p := range providers {
		if p.HasRole(string(infer.RoleEmbedding)) {
			embeddingProviders++
		}
		if p.Enabled && p.HasRole(string(infer.RoleChat)) {
			chatProviders++
			enabledChat = append(enabledChat, storeProviderLite{
				Name: p.Name, Kind: p.Kind, ConsecFails: s.Router.Health(p.ID).ConsecFails,
				BreakerOpen: s.Router.Health(p.ID).BreakerOpen,
			})
		}
	}
	openBreakers := 0
	for _, p := range enabledChat {
		if p.BreakerOpen {
			openBreakers++
		}
	}
	switch {
	case chatProviders == 0:
		items = append(items, readinessItem{ID: "providers", Status: "not_configured",
			Summary: "No enabled chat provider is configured.",
			Next:    "Open Store to add a cloud preset or install a local model, or add one in Vault → Providers."})
	case openBreakers > 0:
		items = append(items, readinessItem{ID: "providers", Status: "degraded",
			Summary: "Some chat providers have tripped their circuit breaker after repeated failures.",
			Next:    "Check keys/endpoints in Vault → Provider health, then probe again.",
			Detail:  map[string]any{"enabled_chat": chatProviders, "open_breakers": openBreakers}})
	default:
		items = append(items, readinessItem{ID: "providers", Status: "ok",
			Summary: "At least one chat provider is enabled.",
			Detail:  map[string]any{"enabled_chat": chatProviders}})
	}

	// --- local runtime + models -------------------------------------------
	runtimePresent := s.effectiveRuntimePath() != ""
	models := s.DL.InstalledModels()
	if runtimePresent && len(models) > 0 {
		items = append(items, readinessItem{ID: "local_model", Status: "ok",
			Summary: "Local llama.cpp runtime and at least one model are installed.",
			Detail:  map[string]any{"models_installed": len(models)}})
	} else if !runtimePresent && len(models) == 0 {
		items = append(items, readinessItem{ID: "local_model", Status: "not_configured",
			Summary: "No local runtime or model installed (cloud providers still work).",
			Next:    "Open Store → one-tap setup to install the phone-tier local model."})
	} else if !runtimePresent {
		items = append(items, readinessItem{ID: "local_model", Status: "degraded",
			Summary: "Model files exist but the llama.cpp runtime is missing.",
			Next:    "Open Store and install the runtime.",
			Detail:  map[string]any{"models_installed": len(models)}})
	} else {
		items = append(items, readinessItem{ID: "local_model", Status: "degraded",
			Summary: "Runtime installed but no model downloaded yet.",
			Next:    "Open Store and download a model.",
			Detail:  map[string]any{"models_installed": 0}})
	}

	// --- embeddings / search index -----------------------------------------
	tags, _ := s.DB.EmbeddingTagStats()
	ann := s.DB.ANNStats()
	embedded := 0
	for _, n := range tags {
		embedded += n
	}
	activeTag := s.activeEmbeddingTag()
	det := s.embedDetection(false)
	switch {
	case det.Status == "unsupported":
		items = append(items, readinessItem{ID: "embeddings", Status: "degraded",
			Summary: "The configured embedding provider does not serve /embeddings.",
			Next:    "Point the provider at an Ollama/OpenAI-compatible /embeddings endpoint, then re-embed.",
			Detail:  map[string]any{"embedded_chunks": embedded, "active_tag": activeTag, "detection": det.Status, "provider": det.Provider}})
	case det.Status == "unreachable":
		items = append(items, readinessItem{ID: "embeddings", Status: "degraded",
			Summary: "Embedding provider unreachable; hash384 fallback is active.",
			Next:    "Check the provider endpoint in Vault → Providers.",
			Detail:  map[string]any{"embedded_chunks": embedded, "active_tag": activeTag, "detection": det.Status}})
	case embedded == 0:
		items = append(items, readinessItem{ID: "embeddings", Status: "not_configured",
			Summary: "No chunks have embeddings yet; lexical search still works.",
			Next:    "Ingest text or run backfill from Memory; semantic search fills in automatically."})
	case ann.StaleRatio > 0.5:
		items = append(items, readinessItem{ID: "embeddings", Status: "degraded",
			Summary: "The vector index is stale relative to the chunk count.",
			Next:    "Vault diagnostics shows the ratio; re-embed from Vault if it stays high.",
			Detail:  map[string]any{"embedded_chunks": embedded, "active_tag": activeTag, "stale_ratio": ann.StaleRatio}})
	default:
		items = append(items, readinessItem{ID: "embeddings", Status: "ok",
			Summary: "Chunks have embeddings and the index is in step.",
			Detail:  map[string]any{"embedded_chunks": embedded, "active_tag": activeTag, "embedding_providers": embeddingProviders}})
	}

	// --- Android bridge + signals ------------------------------------------
	sig, fresh := s.deviceSample()
	bridgeAlive := false
	var bridgeDetail map[string]any
	if out, err := s.callBridge(rContext(), "ping", map[string]any{}); err == nil {
		bridgeAlive = true
		bridgeDetail = out
	}
	switch {
	case bridgeAlive && fresh:
		items = append(items, readinessItem{ID: "android_bridge", Status: "ok",
			Summary: "Android bridge is alive and device signals are fresh.",
			Detail:  androidDetail(bridgeDetail, sig.ScreenOn, sig.Charging, sig.BatteryPct, fresh, sig.UpdatedAt)})
	case bridgeAlive:
		items = append(items, readinessItem{ID: "android_bridge", Status: "degraded",
			Summary: "Android bridge answers, but pushed signals are stale or missing.",
			Next:    "Keep the cognos Android app open once; the foreground service pushes signals every minute.",
			Detail:  androidDetail(bridgeDetail, sig.ScreenOn, sig.Charging, sig.BatteryPct, fresh, sig.UpdatedAt)})
	case fresh:
		items = append(items, readinessItem{ID: "android_bridge", Status: "degraded",
			Summary: "Recent signals arrived but the bridge does not answer now (service may have been reaped).",
			Next:    "Open the cognos Android app; check battery exemption in its Set up row if this repeats. ROG/ASUS: Settings → Battery → cognos → Background activity → Allow + battery optimization → Unrestricted.",
			Detail:  androidDetail(nil, sig.ScreenOn, sig.Charging, sig.BatteryPct, fresh, sig.UpdatedAt)})
	case sig.UpdatedAt.IsZero():
		items = append(items, readinessItem{ID: "android_bridge", Status: "unknown",
			Summary: "No Android bridge contact yet; calendar/contacts/notifications need the wrapper app.",
			Next:    "Install the APK, open it once, and grant permissions from its Set up row."})
	default:
		items = append(items, readinessItem{ID: "android_bridge", Status: "degraded",
			Summary: "Android bridge is not reachable and the last signals are stale.",
			Next:    "Open the cognos Android app; if OEM battery killing is suspected, exempt it from optimization (ROG/ASUS: also allow Background activity). Periodic sync now also rides WorkManager (15-min cadence), which survives better than the FGS heartbeat.",
			Detail:  androidDetail(nil, sig.ScreenOn, sig.Charging, sig.BatteryPct, fresh, sig.UpdatedAt)})
	}

	// --- Eco Sentinel --------------------------------------------------------
	if s.Eco != nil {
		st := s.Eco.Tick(context.Background())
		status := "ok"
		summary := "Brain is active; heavy work is allowed."
		switch st.State {
		case agent.EcoSentinel:
			status = "degraded"
			summary = "Brain is quiet (sentinel): cheap listeners run, heavy work is deferred."
		case agent.EcoCatchUp:
			summary = "Brain is catching up on deferred work."
		}
		qh := s.loadQuietHours()
		ecoNext := "Vault → Eco Sentinel (mode) / Catch-up"
		if qh.Enabled {
			ecoNext = fmt.Sprintf("Quiet hours %s–%s%s — Vault → Eco Sentinel to edit", qh.Start, qh.End, map[bool]string{true: " (active now)", false: ""}[qh.InWindow(time.Now())])
		}
		items = append(items, readinessItem{ID: "eco", Status: status, Summary: summary, Next: ecoNext,
			Detail: map[string]any{
				"mode": st.Mode, "state": st.State, "reasons": st.Reasons,
				"deferred_jobs": st.DeferredJobs, "pending_episodes": st.PendingEpisodes,
				"signals_present": st.Signals.Present, "signals_fresh": st.Signals.Fresh,
				"quiet_hours_enabled": qh.Enabled, "quiet_hours_active": qh.InWindow(time.Now()),
				"quiet_start": qh.Start, "quiet_end": qh.End,
			}})
	} else {
		items = append(items, readinessItem{ID: "eco", Status: "unknown",
			Summary: "Eco Sentinel controller is not wired on this build."})
	}

	// --- background jobs ------------------------------------------------------
	jobs, _ := s.DB.ListJobs()
	enabledJobs, failingJobs := 0, 0
	var lastRun *time.Time
	for _, j := range jobs {
		if j.Enabled {
			enabledJobs++
		}
		if j.LastStatus == "error" || j.LastStatus == "failed" {
			failingJobs++
		}
		if !j.LastRunAt.IsZero() && (lastRun == nil || j.LastRunAt.After(*lastRun)) {
			t := j.LastRunAt
			lastRun = &t
		}
	}
	detail := map[string]any{"jobs_total": len(jobs), "enabled": enabledJobs, "failing": failingJobs}
	if lastRun != nil {
		detail["last_run_at"] = lastRun.Format(time.RFC3339)
	}
	switch {
	case failingJobs > 0:
		items = append(items, readinessItem{ID: "jobs", Status: "degraded",
			Summary: "One or more background jobs last failed.",
			Next:    "Open Vault → Background jobs to see which and why.", Detail: detail})
	case len(jobs) == 0:
		items = append(items, readinessItem{ID: "jobs", Status: "ok",
			Summary: "No scheduled jobs defined.", Detail: detail})
	default:
		items = append(items, readinessItem{ID: "jobs", Status: "ok",
			Summary: "Background jobs are configured without recent failures.", Detail: detail})
	}

	return map[string]any{
		"version":      version.Version,
		"generated_at": now.Format(time.RFC3339),
		"items":        items,
	}
}

type storeProviderLite struct {
	Name        string
	Kind        string
	ConsecFails int
	BreakerOpen bool
}

// androidDetail extracts only safe, allow-listed fields from a bridge ping.
func androidDetail(ping map[string]any, screenOn, charging bool, batteryPct int, fresh bool, updatedAt time.Time) map[string]any {
	d := map[string]any{
		"screen_on": screenOn, "charging": charging, "battery_pct": batteryPct,
		"signals_fresh": fresh,
	}
	if !updatedAt.IsZero() {
		d["signals_updated_at"] = updatedAt.Format(time.RFC3339)
	}
	if ping != nil {
		d["foreground"] = pingBool(ping, "foreground")
		d["notification_access"] = pingBool(ping, "notif_access")
		d["battery_optimization_exempt"] = pingBool(ping, "battery_opt_exempt")
		for _, k := range []string{"screen_on", "charging", "battery_pct"} {
			if v, ok := ping[k]; ok {
				d["ping_"+k] = v
			}
		}
		// v3.7 assistant diagnostics (positively reported only).
		for _, k := range []string{"default_assistant", "assistant_role_held", "voice_component_enabled"} {
			if v, ok := ping[k].(bool); ok {
				d[k] = v
			}
		}
		for _, k := range []string{"default_assistant_pkg", "assist_test_last_result"} {
			if v, ok := ping[k].(string); ok && v != "" {
				d[k] = v
			}
		}
	}
	return d
}

func pingBool(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

func (s *Server) readinessHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	writeJSON(w, 200, s.readiness())
}

// diagnostics builds the redacted bug-report snapshot (allow-list only).
func (s *Server) diagnostics() map[string]any {
	stats, _ := s.DB.Stats()
	providers, _ := s.DB.ListProviders()
	provSummary := []map[string]any{}
	for _, p := range providers {
		h := s.Router.Health(p.ID)
		provSummary = append(provSummary, map[string]any{
			"name": p.Name, "kind": p.Kind, "enabled": p.Enabled,
			"roles": p.Roles, "models": len(p.Models),
			"calls": h.Calls, "failures": h.Failures, "consec_fails": h.ConsecFails,
			"breaker_open": h.BreakerOpen,
			// last_error intentionally omitted: error text can embed endpoints/keys.
		})
	}
	sort.Slice(provSummary, func(i, j int) bool {
		return provSummary[i]["name"].(string) < provSummary[j]["name"].(string)
	})

	jobs, _ := s.DB.ListJobs()
	jobSummary := []map[string]any{}
	var lastJobRun *time.Time
	for _, j := range jobs {
		row := map[string]any{
			"name": j.Name, "schedule_kind": j.ScheduleKind, "action": j.Action,
			"enabled": j.Enabled, "last_status": j.LastStatus,
		}
		if !j.LastRunAt.IsZero() {
			row["last_run_at"] = j.LastRunAt.Format(time.RFC3339)
			if lastJobRun == nil || j.LastRunAt.After(*lastJobRun) {
				t := j.LastRunAt
				lastJobRun = &t
			}
		}
		jobSummary = append(jobSummary, row)
		// last_error omitted for the same reason as provider errors.
	}

	// Audit: actions + timestamps only; detail JSON is never copied across.
	auditActions := []map[string]any{}
	if entries, err := s.DB.ListAudit(50); err == nil {
		for _, e := range entries {
			auditActions = append(auditActions, map[string]any{
				"actor": e.Actor, "action": e.Action, "created_at": e.CreatedAt,
			})
		}
	}

	sig, fresh := s.deviceSample()
	readiness := s.readiness()

	eco := map[string]any{"wired": s.Eco != nil}
	if s.Eco != nil {
		st := s.Eco.Tick(context.Background())
		eco = map[string]any{
			"wired": true, "mode": st.Mode, "state": st.State,
			"deferred_jobs": st.DeferredJobs, "pending_episodes": st.PendingEpisodes,
		}
	}

	downloadJobs := 0
	for _, j := range s.DL.Jobs() {
		if j.Status == download.StatusDownloading || j.Status == download.StatusInstalling {
			downloadJobs++
		}
	}

	out := map[string]any{
		"generated_at":     time.Now().Format(time.RFC3339),
		"version":          version.Version,
		"go":               runtime.Version(),
		"env_kind":         envKind(),
		"uptime_sec":       int64(time.Since(s.StartedAt).Seconds()),
		"vault_counts":     stats,
		"providers":        provSummary,
		"jobs":             jobSummary,
		"download_active":  downloadJobs,
		"installed_models": len(s.DL.InstalledModels()),
		"runtime_present":  s.effectiveRuntimePath() != "",
		"embeddings": map[string]any{
			"active_tag": s.activeEmbeddingTag(),
		},
		"device_signals": map[string]any{
			"known": !sig.UpdatedAt.IsZero(), "fresh": fresh,
			"screen_on": sig.ScreenOn, "charging": sig.Charging, "battery_pct": sig.BatteryPct,
		},
		"eco":           eco,
		"audit_actions": auditActions,
		"readiness":     readiness["items"],
	}
	if lastJobRun != nil {
		out["last_job_run_at"] = lastJobRun.Format(time.RFC3339)
	}
	if tags, err := s.DB.EmbeddingTagStats(); err == nil {
		emb := out["embeddings"].(map[string]any)
		total := 0
		for _, n := range tags {
			total += n
		}
		emb["embedded_chunks"] = total
		emb["tags"] = len(tags)
	}
	return out
}

func (s *Server) diagnosticsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	writeJSON(w, 200, s.diagnostics())
}

func envKind() string {
	return download.DetectEnv("").Kind
}

func rContext() context.Context { return context.Background() }
