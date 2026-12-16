// Provider intelligence: health ledger, circuit breaker, cost accounting,
// API-key pools. All state lives in the vault settings table (survives
// restart); ordering in ProvidersFor becomes health-aware:
//
//	healthy pool (breaker closed, sorted by latency EWMA) → half-open probes
//	→ open breakers last (still attempted when nothing else exists).
package infer

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"cognos/internal/store"
)

// ProviderHealth is the persisted per-provider ledger row.
type ProviderHealth struct {
	ProviderID    int64     `json:"provider_id"`
	Calls         int       `json:"calls"`
	Success       int       `json:"success"`
	Failures      int       `json:"failures"`
	ConsecFails   int       `json:"consec_fails"`
	LatencyEWMAms float64   `json:"latency_ewma_ms"`
	LastOKAt      time.Time `json:"last_ok_at,omitempty"`
	LastFailAt    time.Time `json:"last_fail_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	BreakerOpen   bool      `json:"breaker_open"`
	BreakerUntil  time.Time `json:"breaker_until,omitempty"`
	PromptTokens  int64     `json:"prompt_tokens"`
	CompletionTok int64     `json:"completion_tokens"`
	EstCostUSD    float64   `json:"est_cost_usd"`
}

const (
	breakerThreshold  = 3                // consecutive failures to open
	breakerCooldown   = 60 * time.Second // open duration before half-open probe
	healthSettingPfx  = "prov_health_"
	costSettingPfx    = "prov_cost_"
	keyPoolSettingPfx = "keypool_"
)

// RecordOutcome updates the ledger after a call (success or failure).
func (r *Router) RecordOutcome(p store.Provider, latency time.Duration, usage *Usage, callErr error) {
	if r.DB == nil {
		return
	}
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	h := r.loadHealthLocked(p.ID)
	h.Calls++
	ms := float64(latency.Milliseconds())
	if h.Calls == 1 || h.LatencyEWMAms == 0 {
		h.LatencyEWMAms = ms
	} else {
		h.LatencyEWMAms = 0.8*h.LatencyEWMAms + 0.2*ms
	}
	if callErr == nil {
		h.Success++
		h.ConsecFails = 0
		h.LastOKAt = time.Now()
		h.BreakerOpen = false
		h.BreakerUntil = time.Time{}
		if usage != nil {
			h.PromptTokens += int64(usage.PromptTokens)
			h.CompletionTok += int64(usage.CompletionTokens)
			h.EstCostUSD += estimateCost(p, usage)
		}
	} else {
		h.Failures++
		h.ConsecFails++
		h.LastFailAt = time.Now()
		h.LastError = truncateErr(callErr.Error(), 300)
		if h.ConsecFails >= breakerThreshold {
			h.BreakerOpen = true
			h.BreakerUntil = time.Now().Add(breakerCooldown)
		}
	}
	r.saveHealthLocked(h)
}

// Health returns the ledger for one provider (zero value when unknown).
func (r *Router) Health(providerID int64) ProviderHealth {
	if r.DB == nil {
		return ProviderHealth{}
	}
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	return r.loadHealthLocked(providerID)
}

// AllHealth returns ledgers for the given providers (for UI/stats).
func (r *Router) AllHealth(ids []int64) map[int64]ProviderHealth {
	out := map[int64]ProviderHealth{}
	for _, id := range ids {
		out[id] = r.Health(id)
	}
	return out
}

func (r *Router) loadHealthLocked(id int64) ProviderHealth {
	var h ProviderHealth
	h.ProviderID = id
	if v, ok := r.DB.GetSetting(fmt.Sprintf("%s%d", healthSettingPfx, id)); ok {
		_ = json.Unmarshal([]byte(strings.Trim(v, `" `)), &h)
		h.ProviderID = id
	}
	return h
}

func (r *Router) saveHealthLocked(h ProviderHealth) {
	b, _ := json.Marshal(h)
	_ = r.DB.SetSetting(fmt.Sprintf("%s%d", healthSettingPfx, h.ProviderID), string(b))
}

// breakerState: 0 closed, 1 half-open (cooldown elapsed), 2 open.
func (r *Router) breakerState(h ProviderHealth) int {
	if !h.BreakerOpen {
		return 0
	}
	if time.Now().After(h.BreakerUntil) {
		return 1 // half-open: eligible as last-resort probe
	}
	return 2
}

// orderByHealth reorders providers: closed-breaker by latency EWMA asc,
// then half-open, then open. Stable within equal health (keeps priority).
func (r *Router) orderByHealth(in []store.Provider) []store.Provider {
	if r.DB == nil || len(in) <= 1 {
		return in
	}
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	type scored struct {
		p     store.Provider
		state int
		lat   float64
		idx   int
	}
	var ss []scored
	for i, p := range in {
		h := r.loadHealthLocked(p.ID)
		lat := h.LatencyEWMAms
		if lat == 0 {
			lat = 1e9 // unknown health sorts after measured-healthy
		}
		ss = append(ss, scored{p: p, state: r.breakerState(h), lat: lat, idx: i})
	}
	sort.SliceStable(ss, func(a, b int) bool {
		if ss[a].state != ss[b].state {
			return ss[a].state < ss[b].state
		}
		return ss[a].lat < ss[b].lat
	})
	out := make([]store.Provider, len(ss))
	for i, s := range ss {
		out[i] = s.p
	}
	return out
}

// estimateCost computes a rough USD cost from per-model heuristics. Local
// providers cost 0. Cloud defaults: $2/1M prompt, $8/1M completion for
// frontier-class names; $0.15/$0.60 for mini/small names. Honest label:
// "estimated" — real billing is provider-side.
func estimateCost(p store.Provider, u *Usage) float64 {
	if p.Kind == "local" {
		return 0
	}
	inRate, outRate := 2.0, 8.0 // per 1M tokens
	name := ""
	if len(p.Models) > 0 {
		name = strings.ToLower(p.Models[0])
	}
	if strings.Contains(name, "mini") || strings.Contains(name, "small") || strings.Contains(name, "flash") || strings.Contains(name, "haiku") {
		inRate, outRate = 0.15, 0.60
	}
	return float64(u.PromptTokens)/1e6*inRate + float64(u.CompletionTokens)/1e6*outRate
}

func truncateErr(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---------- active router (package-level doReq key selection) ----------

var activeRouter struct {
	mu sync.Mutex
	r  *Router
}

// SetActiveRouter registers the router doReq consults for key pools.
// Called once at server construction (single-daemon process).
func SetActiveRouter(r *Router) {
	activeRouter.mu.Lock()
	defer activeRouter.mu.Unlock()
	activeRouter.r = r
}

func nextPoolKey(p store.Provider) string {
	activeRouter.mu.Lock()
	r := activeRouter.r
	activeRouter.mu.Unlock()
	if r == nil {
		return ""
	}
	return r.NextKey(p.ID)
}

// ---------- API key pools ----------

// KeyPool is a rotatable set of API keys stored in settings (never returned
// to the UI in full — only counts + masked prefixes).
type KeyPool struct {
	Keys []string `json:"keys"`
	Next int      `json:"next"`
}

// LoadKeyPool reads the pool for a provider. Source of truth is the DB
// providers.keys_json (merged with the legacy api_key); the settings entry
// only carries the round-robin cursor.
func (r *Router) LoadKeyPool(providerID int64) KeyPool {
	var kp KeyPool
	if r.DB == nil {
		return kp
	}
	keys, _ := r.DB.ProviderKeyPool(providerID)
	kp.Keys = keys
	if v, ok := r.DB.GetSetting(fmt.Sprintf("%s%d", keyPoolSettingPfx, providerID)); ok {
		var cur KeyPool
		_ = json.Unmarshal([]byte(strings.Trim(v, `" `)), &cur)
		kp.Next = cur.Next
	}
	return kp
}

// SaveKeyPool persists the pool.
func (r *Router) SaveKeyPool(providerID int64, kp KeyPool) error {
	if r.DB == nil {
		return fmt.Errorf("no db")
	}
	b, _ := json.Marshal(kp)
	return r.DB.SetSetting(fmt.Sprintf("%s%d", keyPoolSettingPfx, providerID), string(b))
}

// NextKey returns the next key in round-robin (advances the cursor), or ""
// when the pool is empty (caller falls back to the provider's static key).
func (r *Router) NextKey(providerID int64) string {
	kp := r.LoadKeyPool(providerID)
	if len(kp.Keys) == 0 {
		return ""
	}
	if kp.Next < 0 || kp.Next >= len(kp.Keys) {
		kp.Next = 0
	}
	k := kp.Keys[kp.Next]
	kp.Next = (kp.Next + 1) % len(kp.Keys)
	_ = r.SaveKeyPool(providerID, kp)
	return k
}

// MarkKeyBad rotates past a rejected key immediately.
func (r *Router) MarkKeyBad(providerID int64) {
	kp := r.LoadKeyPool(providerID)
	if len(kp.Keys) <= 1 {
		return
	}
	kp.Next = (kp.Next + 1) % len(kp.Keys)
	_ = r.SaveKeyPool(providerID, kp)
}

// MaskedKeys returns masked previews safe for UI display.
func MaskedKeys(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		if len(k) <= 8 {
			out[i] = "••••"
		} else {
			out[i] = k[:4] + "…•" + k[len(k)-2:]
		}
	}
	return out
}

// ProbeAllProviders checks every enabled provider's /models reachability
// and records outcomes (used by the health-refresh automation).
func (r *Router) ProbeAllProviders(ctx context.Context) map[int64]bool {
	all, err := r.DB.ListProviders()
	if err != nil {
		return nil
	}
	out := map[int64]bool{}
	for _, p := range all {
		if !p.Enabled {
			continue
		}
		start := time.Now()
		_, err := ProbeModels(ctx, p)
		r.RecordOutcome(p, time.Since(start), nil, err)
		out[p.ID] = err == nil
	}
	return out
}

var _ = sync.Mutex{}
