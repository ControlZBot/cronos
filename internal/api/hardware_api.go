package api

// v4 Stage E: hardware tiers for the ROG Phone 9 Pro class device
// (Snapdragon 8 Elite, 24 GB RAM, 1 TB storage) — and honest scaling for
// smaller phones. Tok/s figures are RESEARCH RANGES for CPU llama.cpp on
// this chip class, always labelled as estimates; the Hexagon NPU path
// (Qualcomm AI Engine Direct / QNN "Genie") is detected-by-presence only
// and never claimed without a QNN build. Parallel-worker profiles show
// the shared-KV arithmetic before applying, with a ≤60% RAM guardrail.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"cognos/internal/download"
	"cognos/internal/store"
)

// TierProfile is one local-worker profile.
type TierProfile struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Slots          int    `json:"slots"`
	ModelTier      string `json:"model_tier"` // scout|main|heavy
	ContextPerSlot int    `json:"context_per_slot"`
	TotalContext   int    `json:"total_context"`
	EstTokS        string `json:"est_tok_s"`
	EstRAMMB       int    `json:"est_ram_mb"`
	Recommendation string `json:"recommendation,omitempty"`
	// MeasuredTokS (v4.1): median decode rate measured on THIS device for
	// models in this profile's tier. Absent (nil) when nothing measured yet
	// — estimates stay estimates until real runs exist.
	MeasuredTokS *store.MeasuredModel `json:"measured_tok_s,omitempty"`
}

// ModelTierInfo augments a catalog model with v4 tier labelling.
type ModelTierInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Params  string `json:"params"`
	Tier    string `json:"tier"` // scout|main|heavy
	EstTokS string `json:"est_tok_s_cpu"`
	Note    string `json:"note"`
}

// tierForParams maps a model param label to scout/main/heavy.
func tierForParams(params string) (tier, tokS, note string) {
	p := strings.ToLower(params)
	switch {
	case strings.Contains(p, "0.5b"), strings.Contains(p, "1b"), strings.Contains(p, "1.5b"):
		return "scout", "30–60 tok/s (CPU estimate)", "Subagent/automation worker tier; fast and cool."
	case strings.Contains(p, "3b"):
		return "scout", "15–30 tok/s (CPU estimate)", "Strong tools for its size; good parallel scout."
	case strings.Contains(p, "7b"), strings.Contains(p, "8b"), strings.Contains(p, "9b"):
		return "main", "5–9 tok/s (CPU estimate)", "Main chat tier on Snapdragon-class CPU. Hexagon NPU needs a QNN/Genie build — not claimed here."
	case strings.Contains(p, "14b"), strings.Contains(p, "32b"), strings.Contains(p, "70b"):
		return "heavy", "1–4 tok/s local CPU (estimate) — prefer cloud", "Largest local that fits thermally, or cloud heavy role."
	default:
		return "main", "varies", "See model card for size/quality trade-offs."
	}
}

// hardwareProfile assembles the device-class readout. (qnnStatus uses
// download.ProbeQNNBinaries indirectly via the install-probe marker.)
var _ = download.ProbeQNNBinaries

func (s *Server) hardwareProfile() map[string]any {
	snap := s.Device.Snapshot(context.Background(), s.Cfg.DataDir)
	ramTotal := snap.MemTotalMB
	ramAvail := snap.MemAvailMB
	class := "unknown"
	recommendation := "RAM visibility limited in this environment — choose tiers in Vault/Store by the labels (unknown is shown, never guessed)."
	switch {
	case ramTotal >= 16*1024:
		class = "flagship (≥16 GB)"
		recommendation = "Parallel workers viable: main + scout (2 slots) or 2×main. Keep model RAM ≤60% of total."
	case ramTotal >= 8*1024:
		class = "upper-mid (8–16 GB)"
		recommendation = "Single main model recommended; scout-only second instance if thermals allow."
	case ramTotal > 0:
		class = "phone (4–8 GB)"
		recommendation = "Single scout/main model; avoid parallel instances."
	}
	profiles := []TierProfile{
		{ID: "single-main", Name: "1× main (chat)", Slots: 1, ModelTier: "main", ContextPerSlot: 8192, TotalContext: 8192,
			EstTokS: "5–9 tok/s CPU (7–9B Q4, estimate)", EstRAMMB: 5500, Recommendation: "Default for flagship phones with one strong model."},
		{ID: "main-scout", Name: "main + scout (parallel)", Slots: 2, ModelTier: "main+scout", ContextPerSlot: 4096, TotalContext: 8192,
			EstTokS: "main 5–9 + scout 15–30 tok/s (estimates)", EstRAMMB: 7500, Recommendation: "Subagents run on the scout while chat uses main. Context per slot halves (shared KV budget)."},
		{ID: "dual-main", Name: "2× main (parallel)", Slots: 2, ModelTier: "main", ContextPerSlot: 4096, TotalContext: 8192,
			EstTokS: "5–9 tok/s each when idle; shared bandwidth under load (estimates)", EstRAMMB: 11000, Recommendation: "Two full conversations/verification in parallel. Watch thermals — scout sheds first under pressure."},
		{ID: "scout-only", Name: "scout only (cool + fast)", Slots: 1, ModelTier: "scout", ContextPerSlot: 8192, TotalContext: 8192,
			EstTokS: "15–60 tok/s CPU (estimate)", EstRAMMB: 2200, Recommendation: "Eco-friendly default; best battery thermals."},
	}
	// RAM guardrail flags.
	guard := map[string]any{"model_ram_budget_pct": 60}
	if ramTotal > 0 {
		guard["model_ram_budget_mb"] = int64(float64(ramTotal) * 0.60)
		for i := range profiles {
			if int64(profiles[i].EstRAMMB) > int64(float64(ramTotal)*0.60) {
				profiles[i].Recommendation += " ⚠️ exceeds 60% RAM guardrail on this device."
			}
		}
	}
	return map[string]any{
		"device_class":        class,
		"ram_total_mb":        ramTotal,
		"ram_avail_mb":        ramAvail,
		"thermal_max_c":       snap.ThermalMaxC,
		"has_thermal":         snap.HasThermal,
		"storage_free":        snap.StorageFree,
		"recommendation":      recommendation,
		"profiles":            profiles,
		"guardrail":           guard,
		"npu":                 s.qnnStatus(),
		"geniex":              s.geniexStatusForProfile(),
		"estimate_disclaimer": "Tok/s ranges are research estimates for Snapdragon-8-Elite-class CPU inference, not measurements on your unit. Fields named measured_tok_s / measured are medians from this device's own chat traces (tokens_per_sec over the generation window) and replace estimates only where samples exist.",
	}
}

// measuredForTier picks the best measured stats for a tier: among models
// whose id/provider matches the tier's param class (via tierForParams on
// the model name), prefer most samples, then highest median. Cloud models
// are excluded by exact provider match only when provider is known-local;
// unknown providers are treated by model tier (measured is measured).
func measuredForTier(measured []store.MeasuredModel, tier string) *store.MeasuredModel {
	var best *store.MeasuredModel
	for i := range measured {
		m := measured[i]
		t, _, _ := tierForParams(modelParamsLabel(m.Model))
		if t != tier {
			continue
		}
		if best == nil || m.Samples > best.Samples ||
			(m.Samples == best.Samples && m.TokSMedian > best.TokSMedian) {
			cp := m
			best = &cp
		}
	}
	return best
}

// modelParamsLabel extracts a params-like label from a model id so
// tierForParams can classify measured models (e.g. "llama3.2:3b" → "3b",
// "qwen2.5-7b-instruct-q4_k_m" → "7b"). Unknown ⇒ "" (tierForParams default).
func modelParamsLabel(model string) string {
	lower := strings.ToLower(model)
	for _, p := range []string{"70b", "32b", "14b", "9b", "8b", "7b", "3b", "1.5b", "1b", "0.5b"} {
		if strings.Contains(lower, p) {
			return p
		}
	}
	return ""
}

// qnnPresentReports (v4.1): scan cognos's own runtime/qnn dir plus system
// locations for QNN/Genie artefacts. Status: absent | present_unprobed |
// present_probed (probe marker written by a passing install probe).
// Presence NEVER implies acceleration for the CPU llama.cpp build.
func (s *Server) qnnStatus() map[string]any { return qnnStatusForDir(s.Cfg.DataDir) }

// qnnStatusForDir is the derivation (filesystem reads only) so tests can
// drive absent/unprobed/probed with a temp data dir.
func qnnStatusForDir(dataDir string) map[string]any {
	dirs := []string{
		filepath.Join(dataDir, "runtime", "qnn"),
		"/usr/lib", "/usr/local/lib",
		"/data/data/com.termux/files/usr/lib",
	}
	foundLib := false
	foundBin := ""
	binDirFound := false
	for _, d := range dirs {
		if st, err := os.Stat(filepath.Join(d, "libQnnHtp.so")); err == nil && !st.IsDir() {
			foundLib = true
		}
		for _, n := range []string{"genie-t2t-run", "genie-t2e-run", "genie-app"} {
			if st, err := os.Stat(filepath.Join(d, n)); err == nil && !st.IsDir() {
				foundBin = filepath.Join(d, n)
				binDirFound = true
			}
		}
	}
	status := "absent"
	probed := ""
	if binDirFound {
		status = "present_unprobed"
		if b, err := os.ReadFile(filepath.Join(dataDir, "runtime", "qnn", ".cognos-qnn-probed")); err == nil && len(b) > 0 {
			status = "present_probed"
			probed = string(b)
		}
	}
	return map[string]any{
		"status":      status,
		"detected":    status != "absent",
		"lib_qnn_htp": foundLib,
		"genie_bin":   foundBin,
		"probed_bin":  probed,
		"note":        "Hexagon NPU LLM inference requires a Qualcomm AI Engine Direct / QNN (Genie) build. Stock llama.cpp here runs on CPU; tok/s above are CPU estimates. present_probed means a Genie/QNN binary exec-probed successfully — measured tok/s will show real numbers only after such a model actually runs.",
	}
}

// qnnPresent (legacy presence check, kept for compatibility).
func qnnPresent() bool {
	for _, p := range []string{
		"/usr/lib/libQnnHtp.so", "/usr/local/lib/libQnnHtp.so",
		"/data/data/com.termux/files/usr/lib/libQnnHtp.so",
	} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// POST /api/v1/hardware/qnn-probe → re-run the exec probe over files the
// user placed manually in runtime/qnn/; updates the probed marker.
func (s *Server) qnnProbeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "POST only")
		return
	}
	dir := filepath.Join(s.Cfg.DataDir, "runtime", "qnn")
	bin, ok := download.ProbeQNNBinaries(dir)
	marker := filepath.Join(dir, ".cognos-qnn-probed")
	if ok {
		_ = os.WriteFile(marker, []byte(bin), 0o600)
	} else {
		_ = os.Remove(marker)
	}
	writeJSON(w, 200, map[string]any{"probed": ok, "bin": bin, "npu": qnnStatusForDir(s.Cfg.DataDir)})
}

// GET /api/v1/hardware → profile + tiered model list + vault scale.
func (s *Server) hardwareHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method_not_allowed", "GET only")
		return
	}
	prof := s.hardwareProfile()
	// v4.1 measured tok/s: median decode rates from this device's traces.
	measured, _ := s.DB.MeasuredTokS(500)
	if measured == nil {
		measured = []store.MeasuredModel{}
	}
	prof["measured"] = measured
	if profiles, ok := prof["profiles"].([]TierProfile); ok {
		for i := range profiles {
			// Profile tier may be compound ("main+scout"): attach the
			// primary (first) tier's measured stats.
			primary := strings.SplitN(profiles[i].ModelTier, "+", 2)[0]
			profiles[i].MeasuredTokS = measuredForTier(measured, primary)
		}
		prof["profiles"] = profiles
	}
	// Vault scale (v4 E3): measured counts, never aspirational.
	stats, _ := s.DB.Stats()
	ann := s.DB.ANNStats()
	prof["vault_scale"] = map[string]any{
		"stats":   stats,
		"vectors": ann.Vectors,
		"ann":     ann,
		"note":    "Index health is measured (ANNStats). Single-tag discipline (v3.9): mixed-tag vaults degrade to honest warnings, BM25 still works.",
	}
	writeJSON(w, 200, prof)
}
