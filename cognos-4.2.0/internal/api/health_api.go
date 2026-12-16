// Provider intelligence endpoints: health ledger, probe-all, key pools.
package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cognos/internal/infer"
)

func (s *Server) providerHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	provs, err := s.DB.ListProviders()
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	out := []map[string]any{}
	for _, p := range provs {
		h := s.Router.Health(p.ID)
		kp := s.Router.LoadKeyPool(p.ID)
		out = append(out, map[string]any{
			"provider_id": p.ID, "name": p.Name, "kind": p.Kind,
			"calls": h.Calls, "success": h.Success, "failures": h.Failures,
			"consec_fails":    h.ConsecFails,
			"success_rate":    successRate(h),
			"latency_ewma_ms": h.LatencyEWMAms,
			"last_ok_at":      h.LastOKAt, "last_fail_at": h.LastFailAt,
			"last_error":    h.LastError,
			"breaker_open":  h.BreakerOpen,
			"prompt_tokens": h.PromptTokens, "completion_tokens": h.CompletionTok,
			"est_cost_usd":    h.EstCostUSD,
			"key_pool_size":   len(kp.Keys),
			"key_pool_masked": infer.MaskedKeys(kp.Keys),
		})
	}
	writeJSON(w, 200, out)
}

func successRate(h infer.ProviderHealth) float64 {
	if h.Calls == 0 {
		return 0
	}
	return float64(h.Success) / float64(h.Calls)
}

func (s *Server) providerProbeAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res := s.Router.ProbeAllProviders(ctx)
	writeJSON(w, 200, res)
}

func (s *Server) providerKeyPool(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// /api/v1/providers/{id}/keys
	if len(parts) < 5 {
		writeErr(w, 404, "not_found", "provider id required")
		return
	}
	id, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "provider id must be numeric")
		return
	}
	switch r.Method {
	case "GET":
		kp := s.Router.LoadKeyPool(id)
		writeJSON(w, 200, map[string]any{
			"provider_id": id, "size": len(kp.Keys), "masked": infer.MaskedKeys(kp.Keys),
		})
	case "POST":
		var body struct {
			Keys []string `json:"keys"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		var clean []string
		for _, k := range body.Keys {
			k = strings.TrimSpace(k)
			if k != "" {
				clean = append(clean, k)
			}
		}
		if err := s.DB.SetProviderKeyPool(id, clean); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("keypool_set", map[string]any{"provider_id": id, "size": len(clean)})
		writeJSON(w, 200, map[string]any{"provider_id": id, "size": len(clean), "masked": infer.MaskedKeys(clean)})
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}
