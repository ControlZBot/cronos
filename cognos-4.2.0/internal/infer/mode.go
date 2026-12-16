package infer

import (
	"fmt"
	"strings"

	"cognos/internal/store"
)

// ---------- Cronos Stage 6: explicit Local/API mode ----------
//
// The user picks Local or API globally (Settings). "auto" preserves the
// legacy hybrid behaviour for installs that never chose. Enforcement:
//
//   - Local: only local providers serve reasoning. Never silently cloud.
//   - API:   only cloud providers serve reasoning (explicit mode wins).
//   - Auto:  legacy order (cloud first when configured), unchanged.
//
// Per-request ModeOverride ("local_only"/"cloud_only"/"auto_hybrid")
// still wins for a single turn (existing API contract).
//
// When the selected mode has no provider, ResolveMode falls back ONLY
// when allowFallback is true and labels it; otherwise it returns a
// block reason the API layer turns into a one-tap switch questionnaire.

type CronosMode string

const (
	CronosLocal CronosMode = "local"
	CronosAPI   CronosMode = "api"
	CronosAuto  CronosMode = "auto"
)

// NormalizeCronosMode maps stored/UI spellings to a CronosMode.
func NormalizeCronosMode(s string) CronosMode {
	switch strings.ToLower(strings.TrimSpace(strings.Trim(s, "\" "))) {
	case "local", "local_only", "local-only":
		return CronosLocal
	case "api", "cloud", "cloud_only", "cloud-only":
		return CronosAPI
	default:
		return CronosAuto
	}
}

// CronosModeSetting returns the persisted explicit mode (default auto).
func (r *Router) CronosModeSetting() CronosMode {
	if r.DB == nil {
		return CronosAuto
	}
	return NormalizeCronosMode(r.DB.GetSettingString("cronos_mode", "auto"))
}

// EffectiveMode is the single source of truth for a turn: per-request
// override first, then the explicit Cronos mode, then legacy auto.
func (r *Router) EffectiveMode() CronosMode {
	if r.ModeOverride != "" {
		return NormalizeCronosMode(r.ModeOverride)
	}
	return r.CronosModeSetting()
}

// routerModeString maps a CronosMode back to the legacy ProvidersFor mode.
func routerModeString(m CronosMode) string {
	switch m {
	case CronosLocal:
		return "local_only"
	case CronosAPI:
		return "cloud_only"
	default:
		return "auto_hybrid"
	}
}

// ModeResolution is the outcome of resolving providers for a turn.
type ModeResolution struct {
	Mode              CronosMode
	Providers         []store.Provider
	FallbackLabel     string // non-empty when fallback served the turn
	BlockedReason     string // non-empty when no provider may serve
	QuestionnaireKind string // "mode_switch" when blocked
}

// ResolveMode picks providers for a role under the effective mode.
// sensitive=true means the payload must not leave the device: cloud
// fallback is refused even when labelled (privacy lock wins).
func (r *Router) ResolveMode(role Role, allowFallback, sensitive bool) ModeResolution {
	mode := r.EffectiveMode()
	providers := r.providersForMode(role, routerModeString(mode))
	if len(providers) > 0 {
		return ModeResolution{Mode: mode, Providers: providers}
	}
	// Selected mode unavailable.
	if mode == CronosAuto {
		// Auto with nothing configured: honest empty (heuristic path).
		return ModeResolution{Mode: mode}
	}
	if sensitive {
		return ModeResolution{
			Mode: mode, BlockedReason: fmt.Sprintf("%s mode selected but no %s provider is available; sensitive content cannot fall back to %s",
				mode, modeString(mode), otherString(mode)),
			QuestionnaireKind: "mode_switch",
		}
	}
	if !allowFallback {
		return ModeResolution{
			Mode: mode, BlockedReason: fmt.Sprintf("%s mode selected but no %s provider is available",
				mode, modeString(mode)),
			QuestionnaireKind: "mode_switch",
		}
	}
	fallback := r.providersForMode(role, routerModeString(otherMode(mode)))
	if len(fallback) == 0 {
		return ModeResolution{Mode: mode, BlockedReason: fmt.Sprintf("no %s provider available in either mode", mode), QuestionnaireKind: "mode_switch"}
	}
	return ModeResolution{
		Mode: mode, Providers: fallback,
		FallbackLabel: fmt.Sprintf("fallback: %s mode unavailable, served by %s (labelled, not silent)", mode, otherMode(mode)),
	}
}

func modeString(m CronosMode) string {
	if m == CronosAPI {
		return "API/cloud"
	}
	return "local"
}

func otherString(m CronosMode) string {
	if m == CronosLocal {
		return "cloud"
	}
	return "local"
}

func otherMode(m CronosMode) CronosMode {
	if m == CronosLocal {
		return CronosAPI
	}
	return CronosLocal
}

// providersForMode is ProvidersFor with an explicit mode string (no
// ModeOverride interference), reusing the same filters/ordering.
func (r *Router) providersForMode(role Role, mode string) []store.Provider {
	saved := r.ModeOverride
	r.ModeOverride = mode
	defer func() { r.ModeOverride = saved }()
	return r.ProvidersFor(role)
}
