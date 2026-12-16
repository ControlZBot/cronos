package api

import (
	"strings"
	"time"

	"cognos/internal/store"
)

// effectiveNudgeBand resolves a stored quiet-held nudge to its
// delivered band once deliver_after passes (quiet → digest).
// All other bands pass through; legacy "soon" rows surface as digest.
func effectiveNudgeBand(n store.MemoryNudge, now time.Time) string {
	switch strings.ToLower(strings.TrimSpace(n.Band)) {
	case "quiet":
		if !n.DeliverAfter.IsZero() && !n.DeliverAfter.After(now) {
			return "digest"
		}
		return "quiet"
	case "soon", "":
		return "digest"
	default:
		return strings.ToLower(strings.TrimSpace(n.Band))
	}
}

func clampTriggerKind(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "device_notification", "notification", "fact":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		if strings.TrimSpace(s) == "" {
			return "unknown"
		}
		return "other"
	}
}
