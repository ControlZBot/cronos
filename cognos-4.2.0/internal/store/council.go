package store

// v4.1 council auto-trigger setting: auto-spend is never silent, so the
// default is off. "on_disagreement" lets a parent run invoke one council
// when a verifier child reports dissent (agent-side detection + member
// selection live in internal/agent + internal/api/kernel_api.go).

import (
	"encoding/json"
	"strings"
)

const councilAutoSetting = "council_auto_v41"

// CouncilAutoSettings: Mode off|on_disagreement (default off).
type CouncilAutoSettings struct {
	Mode      string `json:"mode"` // off | on_disagreement
	UpdatedAt string `json:"updated_at,omitempty"`
}

func DefaultCouncilAutoSettings() CouncilAutoSettings {
	return CouncilAutoSettings{Mode: "off"}
}

func (d *DB) GetCouncilAutoSettings() CouncilAutoSettings {
	s := DefaultCouncilAutoSettings()
	if v, ok := d.GetSetting(councilAutoSetting); ok {
		_ = json.Unmarshal([]byte(v), &s)
	}
	s.Mode = strings.ToLower(strings.TrimSpace(s.Mode))
	if s.Mode != "on_disagreement" {
		s.Mode = "off"
	}
	return s
}

func (d *DB) SetCouncilAutoSettings(s CouncilAutoSettings) error {
	s.Mode = strings.ToLower(strings.TrimSpace(s.Mode))
	if s.Mode != "on_disagreement" {
		s.Mode = "off"
	}
	s.UpdatedAt = ts(d.now())
	b, _ := json.Marshal(s)
	return d.SetSetting(councilAutoSetting, string(b))
}
