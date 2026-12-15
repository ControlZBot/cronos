// Integrations status (v3.5): one glance at what is connected, in the
// readiness vocabulary (ok|degraded|unknown|not_configured). No secrets.
package api

import (
	"net/http"
	"os"
	"time"

	"cognos/internal/infer"
)

type integrationItem struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	Next    string `json:"next,omitempty"`
	Deck    string `json:"deck,omitempty"`
	Detail  any    `json:"detail,omitempty"`
}

func (s *Server) integrationsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	items := []integrationItem{}
	sig, fresh := s.deviceSample()

	// Android bridge + listener
	bridgeAlive := false
	var ping map[string]any
	if out, err := s.callBridge(rContext(), "ping", map[string]any{}); err == nil {
		bridgeAlive = true
		ping = out
	}
	switch {
	case bridgeAlive && fresh:
		items = append(items, integrationItem{ID: "android_bridge", Status: "ok", Summary: "Bridge alive; signals fresh.", Deck: "vault", Detail: androidDetail(ping, sig.ScreenOn, sig.Charging, sig.BatteryPct, fresh, sig.UpdatedAt)})
	case bridgeAlive:
		items = append(items, integrationItem{ID: "android_bridge", Status: "degraded", Summary: "Bridge alive but signals stale/missing.", Next: "Open wrapper once; foreground service pushes every minute.", Deck: "vault"})
	case sig.UpdatedAt.IsZero():
		items = append(items, integrationItem{ID: "android_bridge", Status: "unknown", Summary: "No bridge contact yet.", Next: "Install APK, open once, grant from Set up row.", Deck: "vault"})
	case fresh:
		items = append(items, integrationItem{ID: "android_bridge", Status: "degraded", Summary: "Signals recent but bridge not answering (maybe reaped).", Next: "Open wrapper; check battery exemption if repeating.", Deck: "vault"})
	default:
		items = append(items, integrationItem{ID: "android_bridge", Status: "degraded", Summary: "Bridge unreachable; signals stale.", Next: "Open wrapper app.", Deck: "vault"})
	}

	// Device signals freshness
	if fresh {
		items = append(items, integrationItem{ID: "device_signals", Status: "ok", Summary: "Signals fresh (Eco uses real screen/battery).", Deck: "vault"})
	} else if sig.UpdatedAt.IsZero() {
		items = append(items, integrationItem{ID: "device_signals", Status: "unknown", Summary: "No pushed signals yet; Eco falls back to PRoot readings.", Next: "Open the Android wrapper once.", Deck: "vault"})
	} else {
		items = append(items, integrationItem{ID: "device_signals", Status: "degraded", Summary: "Signals stale; treated as unknown by Eco.", Next: "Keep wrapper service running; exempt battery if OEM kills it.", Deck: "vault"})
	}

	// Notification listener (reported via ping when alive)
	notifOK := bridgeAlive && pingBool(ping, "notif_access")
	if notifOK {
		items = append(items, integrationItem{ID: "notification_listener", Status: "ok", Summary: "Notification access granted (wrapper reports).", Deck: "auto"})
	} else if bridgeAlive {
		items = append(items, integrationItem{ID: "notification_listener", Status: "degraded", Summary: "Notification access not reported/granted.", Next: "Wrapper Set up row → Notification access.", Deck: "vault"})
	} else {
		items = append(items, integrationItem{ID: "notification_listener", Status: "unknown", Summary: "Cannot tell (bridge down).", Next: "Open wrapper to check grants.", Deck: "vault"})
	}

	// Providers
	provs, _ := s.DB.ListProviders()
	enabledChat, embProviders, openBreakers := 0, 0, 0
	for _, p := range provs {
		if p.HasRole(string(infer.RoleEmbedding)) {
			embProviders++
		}
		if p.Enabled && p.HasRole(string(infer.RoleChat)) {
			enabledChat++
			if s.Router != nil && s.Router.Health(p.ID).BreakerOpen {
				openBreakers++
			}
		}
	}
	switch {
	case enabledChat == 0:
		items = append(items, integrationItem{ID: "providers", Status: "not_configured", Summary: "No enabled chat provider.", Next: "Store presets or Vault providers.", Deck: "store"})
	case openBreakers > 0:
		items = append(items, integrationItem{ID: "providers", Status: "degraded", Summary: "Provider breaker(s) open after failures.", Next: "Vault provider health → probe.", Deck: "vault", Detail: map[string]any{"enabled_chat": enabledChat, "open_breakers": openBreakers}})
	default:
		items = append(items, integrationItem{ID: "providers", Status: "ok", Summary: "Chat provider enabled.", Deck: "vault", Detail: map[string]any{"enabled_chat": enabledChat, "embedding_providers": embProviders}})
	}

	// Embeddings endpoint (v3.7 detection: cached probe, honest states)
	{
		det := s.embedDetection(false)
		switch det.Status {
		case "ok":
			items = append(items, integrationItem{ID: "embeddings", Status: "ok", Summary: "Embedding endpoint serves /embeddings" + dimSuffix(det.Dim) + ".", Deck: "vault", Detail: map[string]any{"dim": det.Dim, "provider": det.Provider, "model": det.Model, "checked_at": det.CheckedAt}})
		case "unsupported":
			items = append(items, integrationItem{ID: "embeddings", Status: "degraded", Summary: "Configured embedding provider does not serve /embeddings.", Next: "Use an Ollama/OpenAI-compatible /embeddings endpoint, then re-embed from Vault.", Deck: "vault", Detail: map[string]any{"provider": det.Provider, "detail": det.Detail}})
		case "unreachable":
			items = append(items, integrationItem{ID: "embeddings", Status: "degraded", Summary: "Embedding provider unreachable (hash384 fallback active).", Next: det.Detail, Deck: "vault"})
		case "not_configured":
			items = append(items, integrationItem{ID: "embeddings", Status: "not_configured", Summary: "No embedding provider — hash384 fallback (lexical overlap, labelled).", Next: "Add an embedding provider in Vault, then POST /api/v1/embeddings/reembed.", Deck: "vault", Detail: map[string]any{"runtime_present": det.RuntimePresent, "models_installed": det.ModelsInstalled}})
		default:
			items = append(items, integrationItem{ID: "embeddings", Status: "unknown", Summary: "Embedding endpoint state unknown.", Next: "Vault → Diagnostics shows detection detail.", Deck: "vault"})
		}
	}

	// Local runtime / models
	runtimePresent := s.effectiveRuntimePath() != ""
	models := s.DL.InstalledModels()
	if runtimePresent && len(models) > 0 {
		items = append(items, integrationItem{ID: "local_model", Status: "ok", Summary: "Local runtime + models installed.", Deck: "store", Detail: map[string]any{"models_installed": len(models)}})
	} else {
		items = append(items, integrationItem{ID: "local_model", Status: "not_configured", Summary: "No local runtime/model (cloud still works).", Next: "Store one-tap setup.", Deck: "store"})
	}

	// MCP / interop (always-on daemon surfaces)
	items = append(items, integrationItem{ID: "mcp", Status: "ok", Summary: "MCP + OpenAI-compatible + A2A-lite endpoints served by this daemon.", Next: "cognos mcp-serve for stdio mode.", Deck: "auto"})
	items = append(items, integrationItem{ID: "interop", Status: "ok", Summary: "/v1 chat/embeddings + agent card available.", Deck: "auto"})

	// Skills
	skills, _ := s.DB.ListSkills()
	if len(skills) > 0 {
		items = append(items, integrationItem{ID: "skills", Status: "ok", Summary: "Skills installed.", Deck: "auto", Detail: map[string]any{"count": len(skills)}})
	} else {
		items = append(items, integrationItem{ID: "skills", Status: "not_configured", Summary: "No skills yet.", Next: "Import SKILL.md via Vault or forge a tool.", Deck: "auto"})
	}

	// Watches / RSS (knowledge expansion) - count via watches endpoint table if present
	watchCount := len(s.loadWatches())
	if watchCount > 0 {
		items = append(items, integrationItem{ID: "knowledge_sources", Status: "ok", Summary: "Watched sources configured.", Deck: "memory", Detail: map[string]any{"watches": watchCount}})
	} else {
		items = append(items, integrationItem{ID: "knowledge_sources", Status: "not_configured", Summary: "No watched folders/feeds (ingest still works).", Next: "Memory → Knowledge expansion.", Deck: "memory"})
	}

	// Voice pack presence (best-effort file/env probe, honest unknown)
	voicePresent := false
	if s.Cfg != nil && s.Cfg.DataDir != "" {
		if _, err := os.Stat(s.Cfg.DataDir + "/packs/voice"); err == nil {
			voicePresent = true
		}
	}
	if voicePresent {
		items = append(items, integrationItem{ID: "voice", Status: "ok", Summary: "Voice pack present.", Deck: "chat"})
	} else {
		items = append(items, integrationItem{ID: "voice", Status: "unknown", Summary: "Voice pack not detected here (attach/voice may be unavailable).", Next: "Store media/voice packs if offered.", Deck: "store"})
	}

	writeJSON(w, 200, map[string]any{"generated_at": time.Now().UTC().Format(time.RFC3339), "items": items})
}

func dimSuffix(dim int) string {
	if dim > 0 {
		return " (dim " + itoaSimple(dim) + ")"
	}
	return ""
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
