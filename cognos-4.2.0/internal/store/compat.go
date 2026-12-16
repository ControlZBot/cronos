// Compat convenience methods bridging the vault core API to the API/agent
// layers. Kept in one file so the core store stays reviewable.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ---------- provider helpers ----------

// HasRole reports whether the provider serves the given role.
func (p Provider) HasRole(role string) bool {
	if len(p.Roles) == 0 {
		return role == "chat"
	}
	for _, r := range p.Roles {
		if strings.EqualFold(r, role) {
			return true
		}
	}
	return false
}

// ---------- relation query helpers ----------

// SalienceEffective computes decayed salience against now (days since created).
func (r Relation) SalienceEffective(now time.Time, _ int) float64 {
	return effectiveSalience(r.Salience, r.Pinned, r.AccessCount, ParseTS(r.CreatedAt), now)
}

// ActiveRelationsFiltered returns active relations filtered by subject/predicate.
func (d *DB) ActiveRelationsFiltered(subject, predicate string, limit int) ([]Relation, error) {
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT r.id,r.subject_id,s.name,r.predicate,COALESCE(r.object_entity_id,0),COALESCE(r.object_text,''),
	 r.confidence,r.valid_from,COALESCE(r.invalidated_at,''),r.salience,r.pinned,r.access_count,
	 COALESCE(r.provenance_episode_id,0),r.provenance,r.created_at
	 FROM relations r JOIN entities s ON s.id=r.subject_id WHERE r.invalidated_at IS NULL`
	var args []any
	if subject != "" {
		q += ` AND s.norm_name=?`
		args = append(args, normKey(subject))
	}
	if predicate != "" {
		q += ` AND r.predicate=?`
		args = append(args, predicate)
	}
	q += ` ORDER BY r.salience DESC, r.updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Relation
	for rows.Next() {
		var r Relation
		var pin int
		var oe, pe int64
		if err := rows.Scan(&r.ID, &r.SubjectID, &r.Subject, &r.Predicate, &oe, &r.Object, &r.Confidence, &r.ValidFrom, &r.InvalidatedAt, &r.Salience, &pin, &r.AccessCount, &pe, &r.Provenance, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.ObjectEntityID = oe
		r.ProvenanceEpisode = pe
		r.Pinned = pin != 0
		r.Effective = effectiveSalience(r.Salience, r.Pinned, r.AccessCount, ParseTS(r.CreatedAt), d.now())
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListEntitiesFiltered returns entities optionally filtered by kind.
func (d *DB) ListEntitiesFiltered(kind string, limit int) ([]Entity, error) {
	if limit <= 0 {
		limit = 200
	}
	if kind == "" {
		return d.ListEntities(limit)
	}
	rows, err := d.sql.Query(`SELECT id,kind,name,norm_name,salience,pinned,access_count,first_seen_at,last_seen_at FROM entities WHERE kind=? ORDER BY salience DESC, access_count DESC LIMIT ?`, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entity
	for rows.Next() {
		var e Entity
		var pin int
		if err := rows.Scan(&e.ID, &e.Kind, &e.Name, &e.NormName, &e.Salience, &pin, &e.AccessCount, &e.FirstSeenAt, &e.LastSeenAt); err != nil {
			return nil, err
		}
		e.Pinned = pin != 0
		e.Effective = effectiveSalience(e.Salience, e.Pinned, e.AccessCount, ParseTS(e.LastSeenAt), d.now())
		out = append(out, e)
	}
	return out, rows.Err()
}

// InvalidateRelationReason invalidates with an auditable reason in the event.
func (d *DB) InvalidateRelationReason(id int64, reason string) error {
	now := ts(d.now())
	_, err := d.sql.Exec(`UPDATE relations SET invalidated_at=?, updated_at=? WHERE id=? AND invalidated_at IS NULL`, now, now, id)
	if err == nil {
		d.logEvent(id, 0, "invalidated", map[string]any{"reason": reason})
	}
	return err
}

// RelationByID returns a relation by id (public wrapper).
func (d *DB) RelationByID(id int64) (*Relation, error) { return d.getRelation(id) }

// KnowledgeUpdate is one supersession receipt (old fact → new fact).
type KnowledgeUpdate struct {
	Subject   string `json:"subject"`
	Predicate string `json:"predicate"`
	OldObject string `json:"old_object"`
	NewObject string `json:"new_object"`
	OldID     int64  `json:"old_id"`
	NewID     int64  `json:"new_id"`
	At        string `json:"at"`
}

// RecentKnowledgeUpdates returns the newest supersessions (v3.9 Stage 5),
// pairing each invalidated fact with its successor on the same
// subject+predicate. Extractive only — no inference beyond stored receipts.
func (d *DB) RecentKnowledgeUpdates(limit int) ([]KnowledgeUpdate, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := d.sql.Query(`SELECT o.id, s.name, o.predicate, COALESCE(o.object_text,''),
		n.id, COALESCE(n.object_text,''), COALESCE(o.invalidated_at,'')
		FROM relations o
		JOIN entities s ON s.id=o.subject_id
		JOIN relations n ON n.subject_id=o.subject_id AND n.predicate=o.predicate
			AND n.invalidated_at IS NULL AND n.id<>o.id AND n.created_at>=COALESCE(o.invalidated_at,'')
		WHERE o.invalidated_at IS NOT NULL
		ORDER BY o.invalidated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KnowledgeUpdate{}
	for rows.Next() {
		var u KnowledgeUpdate
		if err := rows.Scan(&u.OldID, &u.Subject, &u.Predicate, &u.OldObject, &u.NewID, &u.NewObject, &u.At); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// KnowledgeUpdatesForEntity returns supersessions for one subject (v3.9).
func (d *DB) KnowledgeUpdatesForEntity(subject string, limit int) ([]KnowledgeUpdate, error) {
	all, err := d.RecentKnowledgeUpdates(200)
	if err != nil {
		return nil, err
	}
	out := []KnowledgeUpdate{}
	for _, u := range all {
		if strings.EqualFold(u.Subject, subject) {
			out = append(out, u)
			if len(out) >= limit && limit > 0 {
				break
			}
		}
	}
	return out, nil
}

// ---------- session/episode conveniences ----------

// SetSessionMode updates a session's provider mode.
func (d *DB) SetSessionMode(id int64, mode string) error {
	if mode == "" {
		mode = "auto_hybrid"
	}
	_, err := d.sql.Exec(`UPDATE sessions SET provider_mode=?, updated_at=? WHERE id=?`, mode, ts(d.now()), id)
	return err
}

// AddEpisode appends an episode and returns its id (typed convenience over AppendEpisode).
func (d *DB) AddEpisode(sessionID int64, role, content, provider, model string, latencyMs int64, tokIn, tokOut int, tools, trace any) (int64, error) {
	e := &Episode{SessionID: sessionID, Role: role, Content: content, Provider: provider, Model: model, LatencyMs: latencyMs, TokensIn: tokIn, TokensOut: tokOut}
	if s, ok := tools.(string); ok {
		e.ToolCallsJSON = s
	}
	if s, ok := trace.(string); ok && s != "" {
		e.ContextTraceJSON = s
	}
	if err := d.AppendEpisode(e); err != nil {
		return 0, err
	}
	return e.ID, nil
}

// ListEpisodes returns recent episodes for a session, chronological (oldest first).
func (d *DB) ListEpisodes(sessionID int64, n int) ([]Episode, error) {
	if n <= 0 {
		n = 50
	}
	rows, err := d.sql.Query(`SELECT id,session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at FROM episodes WHERE session_id=? ORDER BY id DESC LIMIT ?`, sessionID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rev []Episode
	for rows.Next() {
		var e Episode
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Role, &e.Content, &e.Provider, &e.Model, &e.LatencyMs, &e.TokensIn, &e.TokensOut, &e.ToolCallsJSON, &e.ContextTraceJSON, &e.TagsJSON, &e.CreatedAt); err != nil {
			return nil, err
		}
		rev = append(rev, e)
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	if reacts, err := d.ListReactions(sessionID); err == nil {
		for i := range rev {
			if r, ok := reacts[rev[i].ID]; ok {
				rev[i].Reaction = r
			}
		}
	}
	return rev, rows.Err()
}

// ---------- settings ----------

// DeleteSetting removes a settings key.
func (d *DB) DeleteSetting(key string) error {
	_, err := d.sql.Exec(`DELETE FROM settings WHERE key=?`, key)
	return err
}

// AllSettings returns every settings key.
func (d *DB) AllSettings() (map[string]string, error) {
	rows, err := d.sql.Query(`SELECT key,value_json FROM settings ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ---------- type aliases for ergonomic callers ----------

// Embedding is a dense vector (alias kept for infer/ingest callers).
type Embedding = []float32

// ---------- search conveniences ----------

// SearchHybrid is a convenience over HybridSearch with a hash/query embedding.
// Deprecated path kept for tests/tools; chat uses SearchHybridWithEmbedder.
func (d *DB) SearchHybrid(query string, limit, candK int) ([]Hit, error) {
	qv := HashEmbedding(query)
	return d.HybridSearch(query, SearchParams{Limit: limit, QueryVec: qv})
}

// SearchHybridWithEmbedder (v3.9) threads a real embedder when configured:
// embed(text) is tried first; on error/absence it falls back to HashEmbedding
// (honest: callers record embedder_mode separately). activeTag restricts
// vector candidates to single-tag cosine (empty = legacy all-tags).
func (d *DB) SearchHybridWithEmbedder(query string, limit, candK int, embed func(string) (Embedding, error), activeTag string) ([]Hit, string, error) {
	mode := "hash_fallback"
	var qv []float32
	if embed != nil {
		if emb, err := embed(query); err == nil && len(emb) > 0 {
			qv = emb
			mode = "real"
		}
	}
	if qv == nil {
		qv = HashEmbedding(query)
	}
	hits, err := d.HybridSearch(query, SearchParams{Limit: limit, QueryVec: qv, CandK: candK, ActiveTag: activeTag})
	return hits, mode, err
}

// TraceAgg is one section's average in the trace aggregator.
type TraceAgg struct {
	AvgTokens float64 `json:"avg_tokens"`
	Samples   int     `json:"samples"`
}

// TraceAverages aggregates context_trace section tokens (v3.9 calibration).
type TraceAverages struct {
	Samples  int                 `json:"samples"`
	Sections map[string]TraceAgg `json:"sections"`
}

// TraceSectionAverages reads the last n episodes' context traces and
// averages per-section tokens. Metadata only; malformed traces skipped.
func (d *DB) TraceSectionAverages(n int) (TraceAverages, error) {
	if n <= 0 {
		n = 200
	}
	rows, err := d.sql.Query(`SELECT context_trace_json FROM episodes WHERE context_trace_json LIKE '%sections%' ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return TraceAverages{Sections: map[string]TraceAgg{}}, err
	}
	defer rows.Close()
	type sec struct {
		Name   string `json:"name"`
		Tokens int    `json:"tokens"`
	}
	type tr struct {
		Sections []sec `json:"sections"`
	}
	sums := map[string]int{}
	counts := map[string]int{}
	samples := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var t tr
		if err := json.Unmarshal([]byte(raw), &t); err != nil || len(t.Sections) == 0 {
			continue
		}
		samples++
		for _, s := range t.Sections {
			sums[s.Name] += s.Tokens
			counts[s.Name]++
		}
	}
	out := TraceAverages{Samples: samples, Sections: map[string]TraceAgg{}}
	for name, c := range counts {
		out.Sections[name] = TraceAgg{AvgTokens: float64(sums[name]) / float64(samples), Samples: c}
	}
	return out, rows.Err()
}

// ChunksWithoutEmbeddings lists chunks lacking embeddings (re-embed pass).
func (d *DB) ChunksWithoutEmbeddings(limit int) ([]ChunkRef, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := d.sql.Query(`SELECT id,text FROM chunks WHERE embedding IS NULL ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChunkRef
	for rows.Next() {
		var c ChunkRef
		if err := rows.Scan(&c.ID, &c.Text); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChunkRef is a minimal chunk reference.
type ChunkRef struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

// SetChunkEmbedding stores an embedding for a chunk.
func (d *DB) SetChunkEmbedding(id int64, emb []float32) error {
	return d.SetChunkEmbeddingTagged(id, emb, "")
}

// SetChunkEmbeddingTagged stores an embedding + model tag and feeds the ANN.
func (d *DB) SetChunkEmbeddingTagged(id int64, emb []float32, tag string) error {
	if _, err := d.sql.Exec(`UPDATE chunks SET embedding=?, embedding_dim=?, embedding_tag=? WHERE id=?`, EncodeEmbedding(emb), len(emb), tag, id); err != nil {
		return err
	}
	d.ANN().Add(id, emb)
	return nil
}

// ChunksWithTagOtherThan lists chunks whose embedding tag differs from tag
// (model-swap re-embed worklist). Chunks with NULL embeddings included.
func (d *DB) ChunksWithTagOtherThan(tag string, limit int) ([]ChunkRef, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := d.sql.Query(`SELECT id,text FROM chunks WHERE embedding IS NULL OR embedding_tag != ? ORDER BY id LIMIT ?`, tag, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChunkRef
	for rows.Next() {
		var c ChunkRef
		if err := rows.Scan(&c.ID, &c.Text); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// EmbeddingTagStats returns chunk counts grouped by embedding_tag.
func (d *DB) EmbeddingTagStats() (map[string]int, error) {
	rows, err := d.sql.Query(`SELECT COALESCE(embedding_tag,''), COUNT(*) FROM chunks GROUP BY embedding_tag`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var tag string
		var n int
		if err := rows.Scan(&tag, &n); err != nil {
			continue
		}
		out[tag] = n
	}
	return out, rows.Err()
}

// ---------- jobs ----------

// Job is a scheduled background task.
type Job struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	ScheduleKind string    `json:"schedule_kind"`
	ScheduleExpr string    `json:"schedule_expr"`
	Action       string    `json:"action"`
	Enabled      bool      `json:"enabled"`
	LastRunAt    time.Time `json:"last_run_at,omitempty"`
	NextRunAt    time.Time `json:"next_run_at,omitempty"`
	LastStatus   string    `json:"last_status"`
	LastError    string    `json:"last_error,omitempty"`
}

// UpsertJob inserts or updates a job by name; returns its id.
func (d *DB) UpsertJob(j Job) (int64, error) {
	en := 0
	if j.Enabled {
		en = 1
	}
	var next, last any
	if !j.NextRunAt.IsZero() {
		next = ts(j.NextRunAt)
	}
	if !j.LastRunAt.IsZero() {
		last = ts(j.LastRunAt)
	}
	_, err := d.sql.Exec(`INSERT INTO jobs(name,schedule_kind,schedule_expr,action,enabled,last_run_at,next_run_at,last_status,last_error)
	 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET schedule_kind=excluded.schedule_kind,
	 schedule_expr=excluded.schedule_expr,action=excluded.action,enabled=excluded.enabled,
	 next_run_at=excluded.next_run_at`,
		j.Name, j.ScheduleKind, j.ScheduleExpr, j.Action, en, last, next, j.LastStatus, j.LastError)
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.sql.QueryRow(`SELECT id FROM jobs WHERE name=?`, j.Name).Scan(&id)
	return id, err
}

// CreateJob inserts a job (alias used by seed logic).
func (d *DB) CreateJob(j Job) (int64, error) { return d.UpsertJob(j) }

// ListJobs returns all jobs ordered by name.
func (d *DB) ListJobs() ([]Job, error) {
	rows, err := d.sql.Query(`SELECT id,name,schedule_kind,schedule_expr,action,enabled,last_run_at,next_run_at,last_status,last_error FROM jobs ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		var en int
		var last, next sql.NullString
		if err := rows.Scan(&j.ID, &j.Name, &j.ScheduleKind, &j.ScheduleExpr, &j.Action, &en, &last, &next, &j.LastStatus, &j.LastError); err != nil {
			return nil, err
		}
		j.Enabled = en != 0
		if last.Valid && last.String != "" {
			j.LastRunAt = ParseTS(last.String)
		}
		if next.Valid && next.String != "" {
			j.NextRunAt = ParseTS(next.String)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// MarkJobRun records a run outcome + next fire time.
func (d *DB) MarkJobRun(id int64, next time.Time, status, errStr string) error {
	_, err := d.sql.Exec(`UPDATE jobs SET last_run_at=?, next_run_at=?, last_status=?, last_error=? WHERE id=?`,
		ts(d.now()), ts(next), status, errStr, id)
	return err
}

// DeleteJob removes a job.
func (d *DB) DeleteJob(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM jobs WHERE id=?`, id)
	return err
}

// ---------- processes (supervisor registry) ----------

// ProcInfo is a supervised-process registry row.
type ProcInfo struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	PID           int    `json:"pid"`
	Command       string `json:"command"`
	ArgsJSON      string `json:"args_json"`
	Status        string `json:"status"`
	StartedAt     string `json:"started_at,omitempty"`
	ExitedAt      string `json:"exited_at,omitempty"`
	ExitCode      *int   `json:"exit_code,omitempty"`
	LogPath       string `json:"log_path"`
	RestartPolicy string `json:"restart_policy"`
	RestartCount  int    `json:"restart_count"`
}

// AddProcess registers a started process.
func (d *DB) AddProcess(name string, pid int, command, argsJSON, logPath, policy string) (int64, error) {
	now := ts(d.now())
	_, err := d.sql.Exec(`INSERT INTO processes(name,pid,command,args_json,status,started_at,log_path,restart_policy)
	 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET pid=excluded.pid,command=excluded.command,
	 args_json=excluded.args_json,status='running',started_at=excluded.started_at,exited_at=NULL,exit_code=NULL,log_path=excluded.log_path,restart_policy=excluded.restart_policy`,
		name, pid, command, argsJSON, "running", now, logPath, policy)
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.sql.QueryRow(`SELECT id FROM processes WHERE name=?`, name).Scan(&id)
	return id, err
}

// ListProcesses returns all supervised processes.
func (d *DB) ListProcesses() ([]ProcInfo, error) {
	rows, err := d.sql.Query(`SELECT id,name,pid,command,args_json,status,COALESCE(started_at,''),COALESCE(exited_at,''),exit_code,log_path,restart_policy,restart_count FROM processes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProcInfo
	for rows.Next() {
		var p ProcInfo
		var ec sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Name, &p.PID, &p.Command, &p.ArgsJSON, &p.Status, &p.StartedAt, &p.ExitedAt, &ec, &p.LogPath, &p.RestartPolicy, &p.RestartCount); err != nil {
			return nil, err
		}
		if ec.Valid {
			v := int(ec.Int64)
			p.ExitCode = &v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateProcessExit marks a process exited with a code.
func (d *DB) UpdateProcessExit(id int64, code int) error {
	_, err := d.sql.Exec(`UPDATE processes SET status='exited', exited_at=?, exit_code=? WHERE id=?`, ts(d.now()), code, id)
	return err
}

// UpdateProcessStatus sets a process status (and optional pid).
func (d *DB) UpdateProcessStatus(id int64, status string, pid int) error {
	_, err := d.sql.Exec(`UPDATE processes SET status=?, pid=? WHERE id=?`, status, pid, id)
	return err
}

// ---------- cartridges ----------

// Cartridge is a mounted read-only knowledge pack row.
type Cartridge struct {
	ID         int64  `json:"id"`
	Path       string `json:"path"`
	Title      string `json:"title"`
	Enabled    bool   `json:"enabled"`
	ChunkCount int    `json:"chunk_count"`
	Status     string `json:"status"`
	MountedAt  string `json:"mounted_at,omitempty"`
}

// UpsertCartridge inserts/updates a cartridge row by path.
func (d *DB) UpsertCartridge(path, title string, chunkCount int, status string) (*Cartridge, error) {
	_, err := d.sql.Exec(`INSERT INTO cartridges(path,title,enabled,chunk_count,status,mounted_at)
	 VALUES(?,?,1,?,?,?) ON CONFLICT(path) DO UPDATE SET title=excluded.title,chunk_count=excluded.chunk_count,status=excluded.status,mounted_at=excluded.mounted_at,enabled=1`,
		path, title, chunkCount, status, ts(d.now()))
	if err != nil {
		return nil, err
	}
	var c Cartridge
	var en int
	err = d.sql.QueryRow(`SELECT id,path,title,enabled,chunk_count,status,COALESCE(mounted_at,'') FROM cartridges WHERE path=?`, path).
		Scan(&c.ID, &c.Path, &c.Title, &en, &c.ChunkCount, &c.Status, &c.MountedAt)
	c.Enabled = en != 0
	if err != nil {
		return nil, fmt.Errorf("cartridge readback: %w", err)
	}
	return &c, nil
}

// ListCartridges returns all cartridges.
func (d *DB) ListCartridges() ([]Cartridge, error) {
	rows, err := d.sql.Query(`SELECT id,path,title,enabled,chunk_count,status,COALESCE(mounted_at,'') FROM cartridges ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Cartridge
	for rows.Next() {
		var c Cartridge
		var en int
		if err := rows.Scan(&c.ID, &c.Path, &c.Title, &en, &c.ChunkCount, &c.Status, &c.MountedAt); err != nil {
			return nil, err
		}
		c.Enabled = en != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetCartridgeEnabled toggles a cartridge.
func (d *DB) SetCartridgeEnabled(id int64, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := d.sql.Exec(`UPDATE cartridges SET enabled=? WHERE id=?`, v, id)
	return err
}

// SearchCartridge searches a read-only cartridge DB (BM25 only — cartridges
// are lexical packs; vectors stay in the personal vault).
func (d *DB) SearchCartridge(path, query string, limit int) ([]Hit, error) {
	if limit <= 0 {
		limit = 8
	}
	cdb, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_query_only=1")
	if err != nil {
		return nil, err
	}
	defer cdb.Close()
	q := fts5Query(query)
	rows, err := cdb.Query(`SELECT rowid,text FROM chunks_fts WHERE chunks_fts MATCH ? ORDER BY bm25(chunks_fts) LIMIT ?`, q, limit)
	if err != nil {
		// Cartridge without FTS table: fall back to LIKE scan.
		rows, err = cdb.Query(`SELECT id,text FROM chunks WHERE text LIKE ? LIMIT ?`, "%"+query+"%", limit)
		if err != nil {
			return nil, fmt.Errorf("cartridge search: %w", err)
		}
	}
	defer rows.Close()
	var out []Hit
	rank := 0
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.ChunkID, &h.Text); err != nil {
			return nil, err
		}
		rank++
		h.BM25Rank = rank
		h.Source = "cartridge"
		h.RRFScore = 1 / float64(RRFK+rank)
		out = append(out, h)
	}
	return out, rows.Err()
}

// ChunkCountCartridge counts chunks in a cartridge (0 on error).
func ChunkCountCartridge(path string) int {
	cdb, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_query_only=1")
	if err != nil {
		return 0
	}
	defer cdb.Close()
	var n int
	_ = cdb.QueryRow(`SELECT COUNT(*) FROM chunks`).Scan(&n)
	return n
}
