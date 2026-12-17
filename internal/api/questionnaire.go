package api

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ---------- Cronos Stage 5: adaptive questionnaires ----------
//
// Questionnaires are answer blocks with type "questionnaire". They are
// used sparingly — only when Cronos is blocked by ambiguity, a missing
// required detail, an approval gate, an escalation choice, or a real
// fork. Shape is adaptive: one question for quick gates, up to four
// related questions for complex decisions. Every question allows a
// typed custom answer and a neutral "none/other" escape. Dismissing is
// skip/neutral: the dependent step stays parked (persisted pending
// decision) while safe independent work may continue.

type QuestionnaireOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type QuestionnaireQuestion struct {
	ID            string                `json:"id"`
	Prompt        string                `json:"prompt"`
	Options       []QuestionnaireOption `json:"options"`
	AllowCustom   bool                  `json:"allow_custom"`
	AllowNone     bool                  `json:"allow_none"`
	Required      bool                  `json:"required"`
	DefaultOption string                `json:"default_option,omitempty"`
}

type QuestionnaireBlock struct {
	Type      string                  `json:"type"` // "questionnaire"
	Title     string                  `json:"title,omitempty"`
	Questions []QuestionnaireQuestion `json:"questions"`
	// DecisionID links this block to a persisted pending decision row.
	DecisionID int64 `json:"decision_id,omitempty"`
}

// BuildQuestionnaire validates and normalizes a questionnaire block.
// Rules: 1–4 questions, 2–4 options each, ids unique, custom/none always
// available (forced on — dismissal must never trap the user).
func BuildQuestionnaire(title string, qs []QuestionnaireQuestion) (map[string]any, error) {
	if len(qs) == 0 || len(qs) > 4 {
		return nil, fmt.Errorf("questionnaire needs 1–4 questions (got %d)", len(qs))
	}
	seenQ := map[string]bool{}
	out := make([]QuestionnaireQuestion, 0, len(qs))
	for i, q := range qs {
		q.Prompt = strings.TrimSpace(q.Prompt)
		if q.Prompt == "" {
			return nil, fmt.Errorf("question %d: prompt required", i+1)
		}
		q.ID = strings.TrimSpace(q.ID)
		if q.ID == "" {
			q.ID = fmt.Sprintf("q%d", i+1)
		}
		if seenQ[q.ID] {
			return nil, fmt.Errorf("duplicate question id %q", q.ID)
		}
		seenQ[q.ID] = true
		if len(q.Options) < 2 || len(q.Options) > 4 {
			return nil, fmt.Errorf("question %q: needs 2–4 options (got %d)", q.ID, len(q.Options))
		}
		seenO := map[string]bool{}
		var opts []QuestionnaireOption
		for j, o := range q.Options {
			o.ID = strings.TrimSpace(o.ID)
			o.Label = strings.TrimSpace(o.Label)
			if o.ID == "" {
				o.ID = fmt.Sprintf("opt%d", j+1)
			}
			if o.Label == "" {
				return nil, fmt.Errorf("question %q option %d: label required", q.ID, j+1)
			}
			if seenO[o.ID] {
				return nil, fmt.Errorf("question %q: duplicate option id %q", q.ID, o.ID)
			}
			seenO[o.ID] = true
			opts = append(opts, o)
		}
		q.Options = opts
		q.AllowCustom = true
		q.AllowNone = true
		out = append(out, q)
	}
	block := QuestionnaireBlock{Type: "questionnaire", Title: strings.TrimSpace(title), Questions: out}
	b, _ := json.Marshal(block)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m, nil
}

// RecallQuestionBlock builds the adaptive clarification questionnaire for
// ambiguous recall: one question, candidate sources as options, custom
// typed answer always allowed. Used when AmbiguousRecall is true.
func RecallQuestionBlock(candidates []map[string]any) (map[string]any, error) {
	var opts []QuestionnaireOption
	for i, c := range candidates {
		label, _ := c["label"].(string)
		label = strings.TrimSpace(label)
		if label == "" {
			if s, ok := c["source"].(string); ok {
				label = s
			}
		}
		if label == "" {
			label = fmt.Sprintf("Candidate %d", i+1)
		}
		desc, _ := c["preview"].(string)
		opts = append(opts, QuestionnaireOption{ID: fmt.Sprintf("cand%d", i+1), Label: label, Description: desc})
		if len(opts) >= 4 {
			break
		}
	}
	if len(opts) < 2 {
		return nil, fmt.Errorf("recall questionnaire needs at least 2 candidates")
	}
	return BuildQuestionnaire("Which one did you mean?", []QuestionnaireQuestion{{
		ID: "source", Prompt: "Which project or file? Pick one, type the exact name, or choose none.",
		Options: opts, Required: true,
	}})
}

// ApprovalQuestionBlock builds the one-tap approval gate used for
// external/irreversible actions without a remembered grant.
func ApprovalQuestionBlock(actionLabel, scope string) (map[string]any, error) {
	return BuildQuestionnaire("Approval needed", []QuestionnaireQuestion{{
		ID: "approve", Prompt: fmt.Sprintf("Allow Cronos to %s?", strings.TrimSpace(actionLabel)),
		Options: []QuestionnaireOption{
			{ID: "allow_once", Label: "Allow once"},
			{ID: "allow_remember", Label: "Allow and remember for this context", Description: "Scope: " + scope},
			{ID: "deny", Label: "Don't allow"},
		}, Required: true,
	}})
}

// EscalationQuestionBlock asks before delegating to a stronger/cloud model.
func EscalationQuestionBlock(kind string) (map[string]any, error) {
	return BuildQuestionnaire("Escalation check", []QuestionnaireQuestion{{
		ID: "escalate", Prompt: fmt.Sprintf("This %s may work better with a stronger model. Escalate?", strings.TrimSpace(kind)),
		Options: []QuestionnaireOption{
			{ID: "escalate", Label: "Yes, escalate this task"},
			{ID: "stay", Label: "No, stay with the current model"},
		}, Required: true,
	}})
}
