package store

// v4 memory completion (Stage C): core blocks (working memory), procedural
// skill proposals, and explicit transaction-time on relations.
// - Core blocks: small pinned text blocks (user model, active project,
//   current intent) stored as settings JSON, always packed first (capped).
// - Skill proposals: successful runs PROPOSE a routine; nothing becomes a
//   skill/prompt-catalog entry without user approval.
// - tx_valid_from: when the system LEARNED the fact (vs valid_from = when
//   it became true). Backfilled from created_at for older rows.

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// ---------- core blocks ----------

const coreBlocksSetting = "core_blocks_v4"

// CoreBlock is one pinned working-memory block.
type CoreBlock struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	UpdatedAt string `json:"updated_at"`
}

// DefaultCoreBlocks are the three seeded blocks (empty text until edited).
func DefaultCoreBlocks() []CoreBlock {
	return []CoreBlock{
		{Name: "user_model", Title: "User model"},
		{Name: "active_project", Title: "Active project"},
		{Name: "current_intent", Title: "Current intent"},
	}
}

// CoreBlockCapTokens caps each block (chars/4 heuristic handled by packer).
const CoreBlockCapChars = 2000

func (d *DB) ListCoreBlocks() []CoreBlock {
	blocks := DefaultCoreBlocks()
	byName := map[string]*CoreBlock{}
	for i := range blocks {
		byName[blocks[i].Name] = &blocks[i]
	}
	if v, ok := d.GetSetting(coreBlocksSetting); ok {
		var stored []CoreBlock
		if json.Unmarshal([]byte(v), &stored) == nil {
			for _, b := range stored {
				if existing, ok := byName[b.Name]; ok {
					*existing = b
				} else {
					blocks = append(blocks, b)
					byName[b.Name] = &blocks[len(blocks)-1]
				}
			}
		}
	}
	// Custom blocks beyond defaults sort after, by name.
	sort.SliceStable(blocks, func(i, j int) bool {
		di, dj := coreBlockOrder(blocks[i].Name), coreBlockOrder(blocks[j].Name)
		if di != dj {
			return di < dj
		}
		return blocks[i].Name < blocks[j].Name
	})
	return blocks
}

func coreBlockOrder(name string) int {
	switch name {
	case "user_model":
		return 0
	case "active_project":
		return 1
	case "current_intent":
		return 2
	}
	return 3
}

// SetCoreBlock updates one block's text (capped, timestamped).
func (d *DB) SetCoreBlock(name, text string) (CoreBlock, error) {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return CoreBlock{}, errEmptyCoreBlockName
	}
	if len(text) > CoreBlockCapChars {
		text = text[:CoreBlockCapChars]
	}
	blocks := d.ListCoreBlocks()
	found := false
	for i := range blocks {
		if blocks[i].Name == name {
			blocks[i].Text = text
			blocks[i].UpdatedAt = ts(d.now())
			found = true
			break
		}
	}
	if !found {
		blocks = append(blocks, CoreBlock{Name: name, Title: name, Text: text, UpdatedAt: ts(d.now())})
	}
	b, _ := json.Marshal(blocks)
	if err := d.SetSetting(coreBlocksSetting, string(b)); err != nil {
		return CoreBlock{}, err
	}
	for _, bl := range blocks {
		if bl.Name == name {
			return bl, nil
		}
	}
	return CoreBlock{}, nil
}

var errEmptyCoreBlockName = &coreBlockError{"core block name required"}

type coreBlockError struct{ s string }

func (e *coreBlockError) Error() string { return e.s }

// CoreBlocksText renders non-empty blocks for packing (title + text lines).
func (d *DB) CoreBlocksText() string {
	var sb strings.Builder
	for _, b := range d.ListCoreBlocks() {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		sb.WriteString("- [" + b.Title + "] " + b.Text + "\n")
	}
	return strings.TrimSpace(sb.String())
}

// ---------- skill proposals (procedural memory) ----------

const skillProposalsSetting = "skill_proposals_v4"

// SkillProposal is a run-suggested routine awaiting approval.
type SkillProposal struct {
	Name      string    `json:"name"`
	Goal      string    `json:"goal"`
	StepsJSON string    `json:"steps_json"`
	RunID     string    `json:"run_id"`
	Status    string    `json:"status"` // proposed|approved|rejected
	CreatedAt time.Time `json:"created_at"`
}

func (d *DB) loadSkillProposals() []SkillProposal {
	var out []SkillProposal
	if v, ok := d.GetSetting(skillProposalsSetting); ok {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

func (d *DB) saveSkillProposals(p []SkillProposal) {
	b, _ := json.Marshal(p)
	_ = d.SetSetting(skillProposalsSetting, string(b))
}

// ProposeSkill records a proposal (deduped by name; cap 50, oldest dropped).
func (d *DB) ProposeSkill(p SkillProposal) error {
	if p.Status == "" {
		p.Status = "proposed"
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = d.now()
	}
	all := d.loadSkillProposals()
	for i := range all {
		if all[i].Name == p.Name {
			all[i] = p
			d.saveSkillProposals(all)
			return nil
		}
	}
	all = append(all, p)
	if len(all) > 50 {
		all = all[len(all)-50:]
	}
	d.saveSkillProposals(all)
	return nil
}

// ListSkillProposals returns proposals newest first.
func (d *DB) ListSkillProposals() []SkillProposal {
	all := d.loadSkillProposals()
	sort.SliceStable(all, func(i, j int) bool { return all[i].CreatedAt.After(all[j].CreatedAt) })
	return all
}

// ResolveSkillProposal approves (creates the skill) or rejects a proposal.
func (d *DB) ResolveSkillProposal(name string, approve bool) (bool, error) {
	all := d.loadSkillProposals()
	for i := range all {
		if all[i].Name == name {
			if approve {
				if _, err := d.UpsertSkill(Skill{Name: all[i].Name, Goal: all[i].Goal, StepsJSON: all[i].StepsJSON}); err != nil {
					return false, err
				}
				all[i].Status = "approved"
			} else {
				all[i].Status = "rejected"
			}
			d.saveSkillProposals(all)
			return true, nil
		}
	}
	return false, nil
}

// ---------- transaction time ----------

// BackfillTxValidFrom fills tx_valid_from from created_at where empty.
// Idempotent; called on boot (cheap UPDATE ... WHERE tx_valid_from=”).
func (d *DB) BackfillTxValidFrom() error {
	_, err := d.sql.Exec(`UPDATE relations SET tx_valid_from=created_at WHERE tx_valid_from=''`)
	return err
}
