package store

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Profile is the user-editable assistant identity (final UI pass).
// Stored as settings JSON under profile_v1. Empty = defaults (byte-identical
// packing to pre-profile behaviour). User text shapes style only; the
// grounding persona always precedes it in Pack().
type Profile struct {
	AssistantName string `json:"assistant_name"`
	Tone          string `json:"tone"`
	Instructions  string `json:"instructions"`
}

const profileSettingKey = "profile_v1"

const (
	profileNameMaxRunes         = 40
	profileInstructionsMaxRunes = 2000
)

// TonePresets maps preset ids to the instruction snippet they expand to.
// The UI shows these verbatim in an editable field; nothing is hidden.
var TonePresets = map[string]string{
	"precise": "Be precise and concise. Prefer facts, numbers, and short sentences over prose.",
	"warm":    "Be warm and encouraging. Acknowledge effort, explain gently, keep answers human.",
	"terse":   "Be terse. Shortest correct answer wins; no preamble, no recap unless asked.",
	"playful": "Be playful where it fits. Light humour is welcome; accuracy always wins over jokes.",
}

// DefaultProfile is the empty profile (assistant identity is always Cronos;
// AssistantName, when set, is the user's conversational nickname for it).
func DefaultProfile() Profile { return Profile{} }

// GetProfile reads the stored profile (defaults when unset or corrupt).
func (d *DB) GetProfile() Profile {
	v, ok := d.GetSetting(profileSettingKey)
	if !ok || strings.TrimSpace(v) == "" {
		return DefaultProfile()
	}
	var p Profile
	if err := json.Unmarshal([]byte(v), &p); err != nil {
		return DefaultProfile()
	}
	return sanitizeProfile(p)
}

// SetProfile validates + persists. Returns the sanitized stored profile.
func (d *DB) SetProfile(p Profile) (Profile, error) {
	p = sanitizeProfile(p)
	b, err := json.Marshal(p)
	if err != nil {
		return Profile{}, err
	}
	if err := d.SetSetting(profileSettingKey, string(b)); err != nil {
		return Profile{}, err
	}
	return p, nil
}

func sanitizeProfile(p Profile) Profile {
	p.AssistantName = truncateRunes(strings.TrimSpace(p.AssistantName), profileNameMaxRunes)
	p.Tone = strings.TrimSpace(strings.ToLower(p.Tone))
	if _, ok := TonePresets[p.Tone]; !ok && p.Tone != "" {
		// Unknown tone ids collapse to empty; instructions carry freeform style.
		p.Tone = ""
	}
	p.Instructions = truncateRunes(strings.TrimSpace(p.Instructions), profileInstructionsMaxRunes)
	return p
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}

// ProfileText renders the profile for Pack()'s system section.
// Empty profile renders "". Name line only when set; tone expands to its
// preset snippet; instructions verbatim. The grounding contract lives in
// personaDefault (prepended by Pack), never duplicated here.
func (d *DB) ProfileText() string {
	p := d.GetProfile()
	var lines []string
	if p.AssistantName != "" {
		lines = append(lines, "You are Cronos. The user also calls you "+p.AssistantName+" conversationally; that nickname never replaces your Cronos identity.")
	}
	if snippet, ok := TonePresets[p.Tone]; ok && snippet != "" {
		lines = append(lines, "Tone: "+snippet)
	}
	if p.Instructions != "" {
		lines = append(lines, "User instructions (follow unless they conflict with accuracy or the grounding rules above):\n"+p.Instructions)
	}
	return strings.Join(lines, "\n")
}
