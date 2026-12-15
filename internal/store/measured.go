package store

// v4.1 measured tok/s feedback loop: aggregates tokens_per_sec recorded
// in assistant episode traces (chat handler) into per-model medians.
// Medians (not means) so one thermally-throttled outlier run cannot
// poison the readout. Only episodes with real provider usage count:
// tokens_out > 0 AND a positive tokens_per_sec in the trace. Heuristic
// (no-provider) replies and malformed traces are excluded, never zeros.

import (
	"encoding/json"
	"sort"
)

// MeasuredModel is one model/provider's measured decode-rate stats.
type MeasuredModel struct {
	Model          string  `json:"model"`
	Provider       string  `json:"provider"`
	Samples        int     `json:"samples"`
	TokSMedian     float64 `json:"tok_s_median"`
	TokSMin        float64 `json:"tok_s_min"`
	TokSMax        float64 `json:"tok_s_max"`
	LastMeasuredAt string  `json:"last_measured_at"`
	Kind           string  `json:"kind"` // always "measured"
}

// measuredTrace is the minimal trace slice the aggregator needs; unknown
// fields are ignored so old/new traces both parse.
type measuredTrace struct {
	TokensPerSec  float64 `json:"tokens_per_sec"`
	HeuristicMode bool    `json:"heuristic_mode"`
	Provider      string  `json:"provider"`
	Model         string  `json:"model"`
}

// MeasuredTokS scans the last n assistant episodes (n<=0 ⇒ 500) and
// groups measured decode rates by (provider, model). Empty DB returns
// an empty slice, not an error.
func (d *DB) MeasuredTokS(n int) ([]MeasuredModel, error) {
	if n <= 0 {
		n = 500
	}
	rows, err := d.sql.Query(`SELECT provider, model, tokens_out, created_at, context_trace_json
		FROM episodes WHERE role='assistant' AND tokens_out > 0 ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return []MeasuredModel{}, err
	}
	defer rows.Close()

	type acc struct {
		m      MeasuredModel
		values []float64
	}
	groups := map[string]*acc{}
	order := []string{}
	for rows.Next() {
		var prov, model, created, raw string
		var tokOut int
		if err := rows.Scan(&prov, &model, &tokOut, &created, &raw); err != nil {
			continue
		}
		if tokOut <= 0 {
			continue
		}
		var t measuredTrace
		if err := json.Unmarshal([]byte(raw), &t); err != nil {
			continue
		}
		if t.HeuristicMode || t.TokensPerSec <= 0 {
			continue
		}
		// Column values win; trace fills gaps (older rows may lack columns).
		if prov == "" {
			prov = t.Provider
		}
		if model == "" {
			model = t.Model
		}
		if model == "" {
			continue
		}
		key := prov + "\x00" + model
		a, ok := groups[key]
		if !ok {
			a = &acc{m: MeasuredModel{Model: model, Provider: prov, Kind: "measured"}}
			groups[key] = a
			order = append(order, key)
		}
		a.values = append(a.values, t.TokensPerSec)
		if created > a.m.LastMeasuredAt {
			a.m.LastMeasuredAt = created
		}
	}
	if err := rows.Err(); err != nil {
		return []MeasuredModel{}, err
	}
	out := make([]MeasuredModel, 0, len(groups))
	for _, key := range order {
		a := groups[key]
		v := append([]float64(nil), a.values...)
		sort.Float64s(v)
		a.m.Samples = len(v)
		a.m.TokSMin = v[0]
		a.m.TokSMax = v[len(v)-1]
		mid := len(v) / 2
		if len(v)%2 == 1 {
			a.m.TokSMedian = v[mid]
		} else {
			a.m.TokSMedian = (v[mid-1] + v[mid]) / 2
		}
		out = append(out, a.m)
	}
	// Most-measured first, then most recent — stable, useful ordering.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Samples != out[j].Samples {
			return out[i].Samples > out[j].Samples
		}
		if out[i].LastMeasuredAt != out[j].LastMeasuredAt {
			return out[i].LastMeasuredAt > out[j].LastMeasuredAt
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}
