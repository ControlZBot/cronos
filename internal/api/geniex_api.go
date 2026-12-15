package api

// v4.2 GenieX bridge probe: POST /api/v1/geniex/probe
//
// The Android APK runs a loopback OpenAI-compatible bridge (GenieXBridge.kt,
// 127.0.0.1:18082) backed by Qualcomm's GenieX SDK — Hexagon NPU via
// llama.cpp GGUF or QAIRT bundles. Probing it here (daemon side) pings
// /health; on success with a loaded model we upsert an enabled local
// provider so routing/council use it transparently, and cache the status
// in settings for the hardware profile. No bridge/model ⇒ honest
// detected:false and NO fake provider is ever registered.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cognos/internal/store"
)

const geniexBridgeBase = "http://127.0.0.1:18082"
const geniexProviderName = "geniex"
const geniexStatusSetting = "geniex_bridge_status_v42"

// geniexHealth mirrors GenieXBridge.kt GET /health.
type geniexHealth struct {
	OK          bool   `json:"ok"`
	Bridge      string `json:"bridge"`
	SDKVersion  string `json:"sdk_version"`
	SDKPinned   string `json:"sdk_pinned"`
	SDKInited   bool   `json:"sdk_inited"`
	ModelLoaded bool   `json:"model_loaded"`
	Model       string `json:"model"`
	Runtime     string `json:"runtime"`
	ComputeUnit string `json:"compute_unit"`
	Chipset     string `json:"chipset"`
	Port        int    `json:"port"`
}

// probeGenieXBridge GETs the bridge /health with a short timeout.
// baseURL override exists for tests (fake bridge on a random port).
func probeGenieXBridge(ctx context.Context, baseURL string) (*geniexHealth, error) {
	if baseURL == "" {
		baseURL = geniexBridgeBase
	}
	ctx2, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx2, http.MethodGet, strings.TrimSuffix(baseURL, "/")+"/health", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 2500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bridge health status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var h geniexHealth
	if err := json.Unmarshal(body, &h); err != nil {
		return nil, fmt.Errorf("bridge health not JSON: %w", err)
	}
	if !h.OK {
		return nil, fmt.Errorf("bridge reports ok=false")
	}
	return &h, nil
}

// geniexStatusForProfile reads the last cached probe result (settings).
// Detected means the bridge answered at some point; probed-now liveness
// is only claimed by the probe endpoint itself.
func (s *Server) geniexStatusForProfile() map[string]any {
	out := map[string]any{
		"detected":     false,
		"probed":       false,
		"sdk_version":  "",
		"model_loaded": false,
		"model":        "",
		"runtime":      "",
		"compute_unit": "",
		"chipset":      "",
		"base_url":     geniexBridgeBase + "/v1",
	}
	if raw, ok := s.DB.GetSetting(geniexStatusSetting); ok && raw != "" {
		var st map[string]any
		if json.Unmarshal([]byte(raw), &st) == nil {
			for k, v := range st {
				out[k] = v
			}
		}
	}
	return out
}

func (s *Server) saveGeniexStatus(st map[string]any) {
	if b, err := json.Marshal(st); err == nil {
		_ = s.DB.SetSetting(geniexStatusSetting, string(b))
	}
}

// POST /api/v1/geniex/probe {base_url?} → probe bridge; register provider
// when a model is loaded. Body base_url is a test/admin override — the
// daemon only ever talks loopback by default.
func (s *Server) geniexProbeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	var body struct {
		BaseURL string `json:"base_url"`
	}
	_ = decodeJSON(r, &body)
	base := strings.TrimSpace(body.BaseURL)
	if base == "" {
		base = geniexBridgeBase
	}

	health, err := probeGenieXBridge(r.Context(), base)
	if err != nil {
		st := map[string]any{
			"detected": false, "probed": true, "error": err.Error(),
			"checked_at": time.Now().UTC().Format(time.RFC3339),
		}
		s.saveGeniexStatus(st)
		s.audit("geniex_probe_failed", map[string]any{"base_url": base, "error": err.Error()})
		writeJSON(w, 200, map[string]any{"detected": false, "probed": true, "error": err.Error(), "geniex": st})
		return
	}

	st := map[string]any{
		"detected":     true,
		"probed":       true,
		"sdk_version":  health.SDKVersion,
		"model_loaded": health.ModelLoaded,
		"model":        health.Model,
		"runtime":      health.Runtime,
		"compute_unit": health.ComputeUnit,
		"chipset":      health.Chipset,
		"base_url":     strings.TrimSuffix(base, "/") + "/v1",
		"checked_at":   time.Now().UTC().Format(time.RFC3339),
	}
	s.saveGeniexStatus(st)

	resp := map[string]any{"detected": true, "probed": true, "geniex": st}
	if health.ModelLoaded && health.Model != "" {
		provURL := strings.TrimSuffix(base, "/") + "/v1"
		p, uerr := s.DB.UpsertProvider(store.Provider{
			Name:          geniexProviderName,
			Kind:          "local",
			BaseURL:       provURL,
			Models:        []string{health.Model},
			Roles:         []string{"main", "scout"},
			Enabled:       true,
			ContextTokens: 4096,
		})
		if uerr != nil {
			writeErr(w, 500, "provider_save_failed", uerr.Error())
			return
		}
		st["provider_registered"] = true
		st["provider_id"] = p.ID
		s.saveGeniexStatus(st)
		s.audit("geniex_provider_registered", map[string]any{
			"model": health.Model, "runtime": health.Runtime,
			"compute_unit": health.ComputeUnit, "base_url": provURL,
		})
		resp["provider_registered"] = true
		resp["provider_id"] = p.ID
	} else {
		// Bridge alive but no model: registers NOTHING (never fake).
		s.audit("geniex_probe_ok_no_model", map[string]any{"sdk_version": health.SDKVersion})
		resp["provider_registered"] = false
		resp["note"] = "bridge alive but no model loaded — place a .gguf or POST /v1/load on the bridge"
	}
	writeJSON(w, 200, resp)
}
