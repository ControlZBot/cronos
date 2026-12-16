// v3 persistence: automations, notifications, persistent agent runs, MCP
// servers, audit log, skills, episode lineage/sensitivity, provider key
// pools + prices. All additive (schemaV3); reads use explicit column lists so
// older binaries ignore the new tables.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ---------- automations ----------

// Automation is one trigger→action rule.
type Automation struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	TriggerKind   string    `json:"trigger_kind"` // interval|cron|event|telemetry|startup
	TriggerExpr   string    `json:"trigger_expr"`
	Action        string    `json:"action"`         // agent_goal|shell|notify|ingest_url|consolidate|decay_pass|webhook|reembed_pass
	ActionPayload string    `json:"action_payload"` // JSON
	Enabled       bool      `json:"enabled"`
	LastFireAt    time.Time `json:"last_fire_at,omitempty"`
	NextFireAt    time.Time `json:"next_fire_at,omitempty"`
	LastStatus    string    `json:"last_status"`
	LastError     string    `json:"last_error,omitempty"`
	CreatedAt     string    `json:"created_at"`
	UpdatedAt     string    `json:"updated_at"`
}

// UpsertAutomation inserts or updates a rule by name.
func (d *DB) UpsertAutomation(a Automation) (int64, error) {
	en := 0
	if a.Enabled {
		en = 1
	}
	now := ts(d.now())
	if a.ActionPayload == "" {
		a.ActionPayload = "{}"
	}
	_, err := d.sql.Exec(`INSERT INTO automations(name,trigger_kind,trigger_expr,action,action_payload,enabled,created_at,updated_at)
	 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET trigger_kind=excluded.trigger_kind,
	 trigger_expr=excluded.trigger_expr, action=excluded.action, action_payload=excluded.action_payload,
	 enabled=excluded.enabled, updated_at=excluded.updated_at`,
		a.Name, a.TriggerKind, a.TriggerExpr, a.Action, a.ActionPayload, en, now, now)
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.sql.QueryRow(`SELECT id FROM automations WHERE name=?`, a.Name).Scan(&id)
	return id, err
}

const automationCols = `id,name,trigger_kind,trigger_expr,action,action_payload,enabled,
 COALESCE(last_fire_at,''),COALESCE(next_fire_at,''),last_status,last_error,created_at,updated_at`

func scanAutomation(rows *sql.Rows) (Automation, error) {
	var a Automation
	var en int
	var lf, nf string
	err := rows.Scan(&a.ID, &a.Name, &a.TriggerKind, &a.TriggerExpr, &a.Action, &a.ActionPayload, &en, &lf, &nf, &a.LastStatus, &a.LastError, &a.CreatedAt, &a.UpdatedAt)
	a.Enabled = en != 0
	if lf != "" {
		a.LastFireAt = ParseTS(lf)
	}
	if nf != "" {
		a.NextFireAt = ParseTS(nf)
	}
	return a, err
}

// ListAutomations returns all rules ordered by name.
func (d *DB) ListAutomations() ([]Automation, error) {
	rows, err := d.sql.Query(`SELECT ` + automationCols + ` FROM automations ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Automation
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteAutomation removes a rule (and its fire log via FK cascade).
func (d *DB) DeleteAutomation(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM automations WHERE id=?`, id)
	return err
}

// MarkAutomationFired records an outcome + next fire time.
func (d *DB) MarkAutomationFired(id int64, next time.Time, status, errStr string) error {
	var nextVal any
	if !next.IsZero() {
		nextVal = ts(next)
	}
	_, err := d.sql.Exec(`UPDATE automations SET last_fire_at=?, next_fire_at=?, last_status=?, last_error=?, updated_at=? WHERE id=?`,
		ts(d.now()), nextVal, status, errStr, ts(d.now()), id)
	return err
}

// RecordAutomationFire appends to the firing log (bounded to last 200/rule by GC in the caller).
func (d *DB) RecordAutomationFire(autoID int64, status, detail string) error {
	_, err := d.sql.Exec(`INSERT INTO automation_fires(automation_id,fired_at,status,detail) VALUES(?,?,?,?)`,
		autoID, ts(d.now()), status, detail)
	return err
}

// AutomationFire is one firing-log row.
type AutomationFire struct {
	ID           int64  `json:"id"`
	AutomationID int64  `json:"automation_id"`
	FiredAt      string `json:"fired_at"`
	Status       string `json:"status"`
	Detail       string `json:"detail"`
}

// ListAutomationFires returns recent firings for one rule.
func (d *DB) ListAutomationFires(autoID int64, limit int) ([]AutomationFire, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := d.sql.Query(`SELECT id,automation_id,fired_at,status,detail FROM automation_fires WHERE automation_id=? ORDER BY id DESC LIMIT ?`, autoID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutomationFire
	for rows.Next() {
		var f AutomationFire
		if err := rows.Scan(&f.ID, &f.AutomationID, &f.FiredAt, &f.Status, &f.Detail); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ---------- notifications ----------

// Notification is one inbox entry.
type Notification struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Kind      string `json:"kind"`
	Read      bool   `json:"read"`
	CreatedAt string `json:"created_at"`
}

// AddNotification inserts an inbox entry (body capped at 4 KB).
func (d *DB) AddNotification(title, body, kind string) (int64, error) {
	if len(body) > 4096 {
		body = body[:4096]
	}
	if kind == "" {
		kind = "info"
	}
	r, err := d.sql.Exec(`INSERT INTO notifications(title,body,kind,read,created_at) VALUES(?,?,?,?,?)`,
		title, body, kind, 0, ts(d.now()))
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	return id, nil
}

// ListNotifications returns newest first; unreadOnly filters.
func (d *DB) ListNotifications(limit int, unreadOnly bool) ([]Notification, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id,title,body,kind,read,created_at FROM notifications`
	if unreadOnly {
		q += ` WHERE read=0`
	}
	q += ` ORDER BY id DESC LIMIT ?`
	rows, err := d.sql.Query(q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notification
	for rows.Next() {
		var n Notification
		var rd int
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &n.Kind, &rd, &n.CreatedAt); err != nil {
			return nil, err
		}
		n.Read = rd != 0
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkNotificationRead marks one (or all when id<=0) read.
func (d *DB) MarkNotificationRead(id int64) error {
	if id <= 0 {
		_, err := d.sql.Exec(`UPDATE notifications SET read=1 WHERE read=0`)
		return err
	}
	_, err := d.sql.Exec(`UPDATE notifications SET read=1 WHERE id=?`, id)
	return err
}

// UnreadNotificationCount returns the unread badge count.
func (d *DB) UnreadNotificationCount() (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM notifications WHERE read=0`).Scan(&n)
	return n, err
}

// ---------- persistent agent runs ----------

// AgentRunRecord is a persisted run row.
type AgentRunRecord struct {
	ID          string `json:"id"`
	Goal        string `json:"goal"`
	Status      string `json:"status"`
	StartedAt   string `json:"started_at"`
	FinishedAt  string `json:"finished_at,omitempty"`
	Error       string `json:"error,omitempty"`
	Source      string `json:"source"`
	ParentRunID string `json:"parent_run_id,omitempty"`
	Depth       int    `json:"depth,omitempty"`
	Role        string `json:"role,omitempty"`
}

// AgentStepRecord is a persisted step row.
type AgentStepRecord struct {
	RunID    string `json:"run_id"`
	Idx      int    `json:"idx"`
	Tool     string `json:"tool"`
	ArgsJSON string `json:"args_json"`
	Output   string `json:"output"`
	Err      string `json:"err,omitempty"`
	Success  bool   `json:"success"`
	At       string `json:"at"`
}

// CreateAgentRun inserts a run row.
func (d *DB) CreateAgentRun(id, goal, source string) error {
	return d.CreateAgentRunTree(id, goal, source, "", 0, "")
}

// CreateAgentRunTree inserts a run row with v4 tree fields (additive columns;
// on pre-v4 DBs the UPDATE is best-effort so old rows still work).
func (d *DB) CreateAgentRunTree(id, goal, source, parent string, depth int, role string) error {
	if source == "" {
		source = "user"
	}
	_, err := d.sql.Exec(`INSERT OR IGNORE INTO agent_runs(id,goal,status,started_at,source) VALUES(?,?,?,?,?)`,
		id, goal, "planning", ts(d.now()), source)
	if err != nil {
		return err
	}
	if parent != "" || depth != 0 || role != "" {
		_, _ = d.sql.Exec(`UPDATE agent_runs SET parent_run_id=?, depth=?, role=? WHERE id=?`, parent, depth, role, id)
	}
	return nil
}

// UpdateAgentRunStatus updates status (+finished_at/error for terminal states).
func (d *DB) UpdateAgentRunStatus(id, status, errStr string) error {
	terminal := status == "done" || status == "failed" || status == "cancelled" || status == "interrupted"
	var fin any
	if terminal {
		fin = ts(d.now())
		_, err := d.sql.Exec(`UPDATE agent_runs SET status=?, finished_at=?, error=? WHERE id=?`, status, fin, errStr, id)
		return err
	}
	_, err := d.sql.Exec(`UPDATE agent_runs SET status=? WHERE id=?`, status, id)
	return err
}

// AddAgentStep persists one step.
func (d *DB) AddAgentStep(runID string, idx int, tool string, args map[string]any, output, errStr string, success bool, at time.Time) error {
	argsJSON, _ := json.Marshal(args)
	succ := 0
	if success {
		succ = 1
	}
	_, err := d.sql.Exec(`INSERT OR REPLACE INTO agent_steps(run_id,idx,tool,args_json,output,err,success,at) VALUES(?,?,?,?,?,?,?,?)`,
		runID, idx, tool, string(argsJSON), output, errStr, succ, ts(at))
	return err
}

// ListAgentRuns returns recent runs newest first.
func (d *DB) ListAgentRuns(limit int) ([]AgentRunRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.sql.Query(`SELECT id,goal,status,started_at,COALESCE(finished_at,''),error,source,
		COALESCE(parent_run_id,''),COALESCE(depth,0),COALESCE(role,'') FROM agent_runs ORDER BY started_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentRunRecord
	for rows.Next() {
		var r AgentRunRecord
		if err := rows.Scan(&r.ID, &r.Goal, &r.Status, &r.StartedAt, &r.FinishedAt, &r.Error, &r.Source, &r.ParentRunID, &r.Depth, &r.Role); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetAgentRun returns one run + its steps.
func (d *DB) GetAgentRun(id string) (*AgentRunRecord, []AgentStepRecord, error) {
	var r AgentRunRecord
	err := d.sql.QueryRow(`SELECT id,goal,status,started_at,COALESCE(finished_at,''),error,source,
		COALESCE(parent_run_id,''),COALESCE(depth,0),COALESCE(role,'') FROM agent_runs WHERE id=?`, id).
		Scan(&r.ID, &r.Goal, &r.Status, &r.StartedAt, &r.FinishedAt, &r.Error, &r.Source, &r.ParentRunID, &r.Depth, &r.Role)
	if err != nil {
		return nil, nil, err
	}
	rows, err := d.sql.Query(`SELECT run_id,idx,tool,args_json,output,err,success,at FROM agent_steps WHERE run_id=? ORDER BY idx`, id)
	if err != nil {
		return &r, nil, err
	}
	defer rows.Close()
	var steps []AgentStepRecord
	for rows.Next() {
		var s AgentStepRecord
		var succ int
		if err := rows.Scan(&s.RunID, &s.Idx, &s.Tool, &s.ArgsJSON, &s.Output, &s.Err, &succ, &s.At); err != nil {
			return &r, steps, err
		}
		s.Success = succ != 0
		steps = append(steps, s)
	}
	return &r, steps, rows.Err()
}

// InterruptStaleRuns marks non-terminal runs from a previous process as interrupted (boot).
func (d *DB) InterruptStaleRuns() (int64, error) {
	r, err := d.sql.Exec(`UPDATE agent_runs SET status='interrupted', finished_at=?, error='interrupted by daemon restart' WHERE status NOT IN ('done','failed','cancelled','interrupted')`, ts(d.now()))
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, nil
}

// ---------- MCP servers ----------

// MCPServerRecord is one configured MCP server.
type MCPServerRecord struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Transport string `json:"transport"` // stdio|http
	Command   string `json:"command"`
	ArgsJSON  string `json:"args_json"`
	URL       string `json:"url"`
	EnvJSON   string `json:"env_json"`
	Enabled   bool   `json:"enabled"`
	Status    string `json:"status"`
	LastError string `json:"last_error,omitempty"`
	CreatedAt string `json:"created_at"`
}

// UpsertMCPServer inserts or updates by name.
func (d *DB) UpsertMCPServer(m MCPServerRecord) (int64, error) {
	en := 0
	if m.Enabled {
		en = 1
	}
	if m.ArgsJSON == "" {
		m.ArgsJSON = "[]"
	}
	if m.EnvJSON == "" {
		m.EnvJSON = "{}"
	}
	if m.Transport == "" {
		m.Transport = "stdio"
	}
	_, err := d.sql.Exec(`INSERT INTO mcp_servers(name,transport,command,args_json,url,env_json,enabled,status,created_at)
	 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET transport=excluded.transport, command=excluded.command,
	 args_json=excluded.args_json, url=excluded.url, env_json=excluded.env_json, enabled=excluded.enabled`,
		m.Name, m.Transport, m.Command, m.ArgsJSON, m.URL, m.EnvJSON, en, "stopped", ts(d.now()))
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.sql.QueryRow(`SELECT id FROM mcp_servers WHERE name=?`, m.Name).Scan(&id)
	return id, err
}

// ListMCPServers returns all servers ordered by name.
func (d *DB) ListMCPServers() ([]MCPServerRecord, error) {
	rows, err := d.sql.Query(`SELECT id,name,transport,command,args_json,url,env_json,enabled,status,last_error,created_at FROM mcp_servers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MCPServerRecord
	for rows.Next() {
		var m MCPServerRecord
		var en int
		if err := rows.Scan(&m.ID, &m.Name, &m.Transport, &m.Command, &m.ArgsJSON, &m.URL, &m.EnvJSON, &en, &m.Status, &m.LastError, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Enabled = en != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMCPServer removes a server by id.
func (d *DB) DeleteMCPServer(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM mcp_servers WHERE id=?`, id)
	return err
}

// SetMCPServerStatus updates connection state.
func (d *DB) SetMCPServerStatus(id int64, status, errStr string) error {
	_, err := d.sql.Exec(`UPDATE mcp_servers SET status=?, last_error=? WHERE id=?`, status, errStr, id)
	return err
}

// ---------- audit log ----------

// AuditEntry is one append-only audit row.
type AuditEntry struct {
	ID        int64  `json:"id"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"created_at"`
}

// Audit appends an audit row (best-effort callers may ignore errors, but the
// API layer logs failures rather than swallowing silently).
func (d *DB) Audit(actor, action string, detail map[string]any) error {
	b, _ := json.Marshal(detail)
	_, err := d.sql.Exec(`INSERT INTO audit_log(actor,action,detail,created_at) VALUES(?,?,?,?)`,
		actor, action, string(b), ts(d.now()))
	return err
}

// ListAudit returns recent audit rows newest first.
func (d *DB) ListAudit(limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT id,actor,action,detail,created_at FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Detail, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------- skills ----------

// Skill is a saved successful-run template. Cronos Stage 10 adds
// provenance (source run), a capability fingerprint (tools it needs),
// and lifecycle state: sandbox (session-only, untested) → permanent
// (verified + approved), or disabled/retired.
type Skill struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Goal         string `json:"goal"`
	StepsJSON    string `json:"steps_json"`
	RunCount     int    `json:"run_count"`
	SuccessCount int    `json:"success_count"`
	LastRunAt    string `json:"last_run_at,omitempty"`
	CreatedAt    string `json:"created_at"`
	// Stage 10 lifecycle fields (empty/legacy rows default sensibly).
	SourceRunID      string `json:"source_run_id,omitempty"`
	CapabilitiesJSON string `json:"capabilities_json,omitempty"`
	State            string `json:"state,omitempty"` // sandbox|permanent|disabled|retired
}

// UpsertSkill inserts or updates a skill by name (does not reset counters).
// Stage 10: lifecycle fields are written on insert; on conflict only
// goal/steps/source/capabilities update (state changes go through
// SetSkillState so promotion stays gated).
func (d *DB) UpsertSkill(s Skill) (int64, error) {
	if s.StepsJSON == "" {
		s.StepsJSON = "[]"
	}
	if s.CapabilitiesJSON == "" {
		s.CapabilitiesJSON = "[]"
	}
	if s.State == "" {
		s.State = "permanent"
	}
	_, err := d.sql.Exec(`INSERT INTO skills(name,goal,steps_json,created_at,source_run_id,capabilities_json,state) VALUES(?,?,?,?,?,?,?)
	 ON CONFLICT(name) DO UPDATE SET goal=excluded.goal, steps_json=excluded.steps_json,
	 source_run_id=excluded.source_run_id, capabilities_json=excluded.capabilities_json`,
		s.Name, s.Goal, s.StepsJSON, ts(d.now()), s.SourceRunID, s.CapabilitiesJSON, s.State)
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.sql.QueryRow(`SELECT id FROM skills WHERE name=?`, s.Name).Scan(&id)
	return id, err
}

// ListSkills returns all skills by name.
func (d *DB) ListSkills() ([]Skill, error) {
	rows, err := d.sql.Query(`SELECT id,name,goal,steps_json,run_count,success_count,COALESCE(last_run_at,''),created_at,
	 COALESCE(source_run_id,''),COALESCE(capabilities_json,'[]'),COALESCE(state,'permanent') FROM skills ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Skill
	for rows.Next() {
		var s Skill
		if err := rows.Scan(&s.ID, &s.Name, &s.Goal, &s.StepsJSON, &s.RunCount, &s.SuccessCount, &s.LastRunAt, &s.CreatedAt,
			&s.SourceRunID, &s.CapabilitiesJSON, &s.State); err != nil {
			return nil, err
		}
		if s.State == "" {
			s.State = "permanent"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetSkillByName returns one skill (nil, false when absent).
func (d *DB) GetSkillByName(name string) (*Skill, bool, error) {
	skills, err := d.ListSkills()
	if err != nil {
		return nil, false, err
	}
	for i := range skills {
		if skills[i].Name == name {
			return &skills[i], true, nil
		}
	}
	return nil, false, nil
}

// SetSkillState transitions lifecycle state (sandbox|permanent|disabled|retired).
func (d *DB) SetSkillState(id int64, state string) error {
	switch state {
	case "sandbox", "permanent", "disabled", "retired":
	default:
		return fmt.Errorf("invalid skill state %q", state)
	}
	res, err := d.sql.Exec(`UPDATE skills SET state=? WHERE id=?`, state, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill #%d not found", id)
	}
	return nil
}

// RecordSkillUse bumps counters after a run.
func (d *DB) RecordSkillUse(id int64, success bool) error {
	succ := 0
	if success {
		succ = 1
	}
	_, err := d.sql.Exec(`UPDATE skills SET run_count=run_count+1, success_count=success_count+?, last_run_at=? WHERE id=?`, succ, ts(d.now()), id)
	return err
}

// DeleteSkill removes a skill.
func (d *DB) DeleteSkill(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM skills WHERE id=?`, id)
	return err
}

// ---------- episode lineage / sensitivity ----------

// SetEpisodeParent links an episode to its parent (branching/regeneration).
func (d *DB) SetEpisodeParent(id, parentID int64) error {
	if parentID <= 0 {
		_, err := d.sql.Exec(`UPDATE episodes SET parent_episode_id=NULL WHERE id=?`, id)
		return err
	}
	_, err := d.sql.Exec(`UPDATE episodes SET parent_episode_id=? WHERE id=?`, parentID, id)
	return err
}

// SetEpisodeSensitivity flags an episode sensitive (excluded from cloud payloads).
func (d *DB) SetEpisodeSensitivity(id int64, sensitive bool) error {
	v := 0
	if sensitive {
		v = 1
	}
	_, err := d.sql.Exec(`UPDATE episodes SET sensitivity=? WHERE id=?`, v, id)
	return err
}

// EpisodeLineage returns (parentID, sensitive) for an episode.
func (d *DB) EpisodeLineage(id int64) (int64, bool, error) {
	var parent sql.NullInt64
	var sens int
	err := d.sql.QueryRow(`SELECT parent_episode_id, sensitivity FROM episodes WHERE id=?`, id).Scan(&parent, &sens)
	if err != nil {
		return 0, false, err
	}
	var p int64
	if parent.Valid {
		p = parent.Int64
	}
	return p, sens != 0, nil
}

// IsEpisodeSensitive reports the sensitivity flag (missing episode ⇒ false).
func (d *DB) IsEpisodeSensitive(id int64) bool {
	_, s, _ := d.EpisodeLineage(id)
	return s
}

// ---------- provider key pools + prices ----------

// ProviderKeyPool returns keys_json parsed, merged with the legacy api_key
// (deduped, order preserved). Never logs values.
func (d *DB) ProviderKeyPool(id int64) ([]string, error) {
	var keysJSON, legacy string
	err := d.sql.QueryRow(`SELECT COALESCE(keys_json,''), COALESCE((SELECT api_key FROM providers WHERE id=?),'') FROM providers WHERE id=?`, id, id).Scan(&keysJSON, &legacy)
	if err != nil {
		return nil, err
	}
	var pool []string
	seen := map[string]bool{}
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			pool = append(pool, k)
		}
	}
	if strings.TrimSpace(keysJSON) != "" {
		var arr []string
		if err := json.Unmarshal([]byte(keysJSON), &arr); err == nil {
			for _, k := range arr {
				add(k)
			}
		}
	}
	add(legacy)
	return pool, nil
}

// SetProviderKeyPool stores the pool (first key also mirrored to api_key for
// legacy readers).
func (d *DB) SetProviderKeyPool(id int64, keys []string) error {
	clean := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			clean = append(clean, k)
		}
	}
	b, _ := json.Marshal(clean)
	first := ""
	if len(clean) > 0 {
		first = clean[0]
	}
	_, err := d.sql.Exec(`UPDATE providers SET keys_json=?, api_key=? WHERE id=?`, string(b), first, id)
	return err
}

// ProviderPrices returns (in,out) USD per 1M tokens (0 = unset).
func (d *DB) ProviderPrices(id int64) (float64, float64, error) {
	var in, out float64
	err := d.sql.QueryRow(`SELECT COALESCE(price_in,0), COALESCE(price_out,0) FROM providers WHERE id=?`, id).Scan(&in, &out)
	return in, out, err
}

// SetProviderPrices stores per-1M-token prices.
func (d *DB) SetProviderPrices(id int64, priceIn, priceOut float64) error {
	_, err := d.sql.Exec(`UPDATE providers SET price_in=?, price_out=? WHERE id=?`, priceIn, priceOut, id)
	return err
}
