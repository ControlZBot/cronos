// Energy policy + LAN status endpoints (Tier 3 energy smarts).
package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"cognos/internal/agent"
	"cognos/internal/config"
)

const energyPolicySetting = "energy_policy"

func (s *Server) loadEnergyPolicy() agent.EnergyPolicy {
	var p agent.EnergyPolicy
	if v, ok := s.DB.GetSetting(energyPolicySetting); ok {
		_ = json.Unmarshal([]byte(strings.Trim(v, `" `)), &p)
	}
	return p
}

func (s *Server) energyPolicy(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		writeJSON(w, 200, s.loadEnergyPolicy())
	case "POST":
		var p agent.EnergyPolicy
		if err := decodeJSON(r, &p); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		b, _ := json.Marshal(p)
		if err := s.DB.SetSetting(energyPolicySetting, string(b)); err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		s.audit("energy_policy_set", map[string]any{"policy": p})
		writeJSON(w, 200, p)
	default:
		writeErr(w, 405, "method_not_allowed", r.Method)
	}
}

// lanStatus reports bind posture for the Vault UI (honest about exposure).
func (s *Server) lanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"addr":           s.Cfg.Addr,
		"lan_enabled":    config.LANEnabled(),
		"paired_devices": len(s.loadDeviceTokens()),
		"note":           "LAN serving requires COGNOS_LAN=1 at boot; pairing codes gate device tokens.",
	})
}
