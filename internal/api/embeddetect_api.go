package api

// Embedding endpoint detection (v3.7): positively probe whether the
// configured embedding provider actually serves /embeddings, and
// whether the managed local runtime could. Results are cached in
// settings with a TTL so status surfaces stay cheap. Unsupported or
// unreachable ⇒ honest unknown/not_configured, never "works".

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"cognos/internal/infer"
)

const embedDetectSetting = "embed_detect_v1"
const embedDetectTTL = 10 * time.Minute

type embedDetection struct {
	Status    string `json:"status"` // ok|unsupported|unreachable|not_configured|unknown
	CheckedAt string `json:"checked_at"`
	Dim       int    `json:"dim,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	Detail    string `json:"detail,omitempty"`
	// Managed local runtime facts (file presence only, no server call).
	RuntimePresent   bool `json:"runtime_present"`
	ModelsInstalled  int  `json:"models_installed"`
	LocalServerKnown bool `json:"local_server_known"`
}

var embedDetectMu sync.Mutex

// embedDetectionCached returns the cached detection (fresh within TTL,
// else re-probes). force=true always re-probes.
func (s *Server) embedDetection(force bool) embedDetection {
	if !force {
		if v, ok := s.DB.GetSetting(embedDetectSetting); ok {
			var d embedDetection
			if json.Unmarshal([]byte(v), &d) == nil {
				if t, err := time.Parse(time.RFC3339, d.CheckedAt); err == nil && time.Since(t) < embedDetectTTL {
					return d
				}
			}
		}
	}
	embedDetectMu.Lock()
	defer embedDetectMu.Unlock()
	d := s.probeEmbeddingsEndpoint()
	d.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	if b, err := json.Marshal(d); err == nil {
		_ = s.DB.SetSetting(embedDetectSetting, string(b))
	}
	return d
}

func (s *Server) probeEmbeddingsEndpoint() embedDetection {
	d := embedDetection{Status: "unknown"}
	d.RuntimePresent = s.effectiveRuntimePath() != ""
	d.ModelsInstalled = len(s.DL.InstalledModels())
	// The managed llama-server loads one GGUF at a time; whether that
	// model serves embeddings depends on the model, which we cannot
	// know without a live call. We only claim local capability when an
	// embedding-role provider exists and probes OK below.
	providers := s.Router.ProvidersFor(infer.RoleEmbedding)
	if len(providers) == 0 {
		d.Status = "not_configured"
		d.Detail = "no embedding-role provider configured (hash384 fallback active)"
		return d
	}
	p := providers[0]
	model := ""
	if len(p.Models) > 0 {
		model = p.Models[0]
	}
	d.Provider = p.Name
	d.Model = model
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	embs, err := infer.Embed(ctx, p, model, []string{"cognos probe"})
	if err != nil {
		msg := err.Error()
		low := strings.ToLower(msg)
		switch {
		case strings.Contains(low, "404") || strings.Contains(low, "not found") || strings.Contains(low, "no such") || strings.Contains(low, "unsupported"):
			d.Status = "unsupported"
			d.Detail = "provider does not serve /embeddings: " + clipErr(msg)
		default:
			d.Status = "unreachable"
			d.Detail = "embedding probe failed: " + clipErr(msg)
		}
		return d
	}
	if len(embs) == 0 || len(embs[0]) == 0 {
		d.Status = "unsupported"
		d.Detail = "provider returned an empty embedding"
		return d
	}
	d.Status = "ok"
	d.Dim = len(embs[0])
	d.LocalServerKnown = p.Kind == "local"
	d.Detail = fmt.Sprintf("serves /embeddings (dim %d)", d.Dim)
	return d
}

func clipErr(s string) string {
	if len(s) > 160 {
		return s[:160]
	}
	return s
}
