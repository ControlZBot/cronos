// Package store owns the SQLite vault: schema, migrations, episodes, chunks,
// hybrid search (FTS5 BM25 + cosine via RRF), temporal graph, providers, jobs.
// Single writer pattern: all writes go through the *sql.DB guarded here; reads
// are safe for concurrent use by database/sql connection pooling.
package store

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// DB wraps the vault connection.
type DB struct {
	sql *sql.DB
	// now is overridable in tests for deterministic decay math.
	now func() time.Time

	// ANN index (lazy; persisted next to the DB file).
	annMu    sync.Mutex
	annIndex *ANNIndex
	annFile  string
}

// Open creates/opens the vault at path, applying pragmas + migrations.
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("store dir: %w", err)
		}
	}
	dsn := path + "?_busy_timeout=5000&_foreign_keys=on&_journal_mode=WAL&_synchronous=NORMAL&_temp_store=MEMORY&_cache_size=-65536"
	raw, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	raw.SetMaxOpenConns(1) // WAL readers still work; 1 writer conn avoids SQLITE_BUSY storms.
	db := &DB{sql: raw, now: time.Now, annFile: annPath(path)}
	// Best-effort pragmas via DSN already; mmap may be ignored under proot.
	if _, err := raw.Exec(`PRAGMA mmap_size=268435456`); err != nil {
		fmt.Fprintf(os.Stderr, "cognos: mmap_size unsupported here (continuing): %v\n", err)
	}
	if err := db.migrate(); err != nil {
		raw.Close()
		return nil, err
	}
	return db, nil
}

// SQL exposes the raw handle for internal packages that need queries.
// Prefer typed methods; this exists for migrations/tests.
func (d *DB) SQL() *sql.DB { return d.sql }

// Close shuts the vault down.
func (d *DB) Close() error { return d.sql.Close() }

// Now returns the store clock.
func (d *DB) Now() time.Time { return d.now() }

const schemaV1 = `
CREATE TABLE IF NOT EXISTS sessions(
 id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL DEFAULT '',
 provider_mode TEXT NOT NULL DEFAULT 'auto_hybrid',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS episodes(
 id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL REFERENCES sessions(id),
 role TEXT NOT NULL, content TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '',
 model TEXT NOT NULL DEFAULT '', latency_ms INTEGER NOT NULL DEFAULT 0,
 tokens_in INTEGER NOT NULL DEFAULT 0, tokens_out INTEGER NOT NULL DEFAULT 0,
 tool_calls_json TEXT NOT NULL DEFAULT '[]', context_trace_json TEXT NOT NULL DEFAULT '{}',
 tags_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_episodes_session ON episodes(session_id, id);
CREATE TABLE IF NOT EXISTS rolling_summaries(
 session_id INTEGER PRIMARY KEY REFERENCES sessions(id), summary_text TEXT NOT NULL DEFAULT '',
 up_to_episode_id INTEGER NOT NULL DEFAULT 0, token_est INTEGER NOT NULL DEFAULT 0,
 kind TEXT NOT NULL DEFAULT 'extractive', updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS documents(
 id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL DEFAULT '',
 source_type TEXT NOT NULL DEFAULT 'paste', source_uri TEXT NOT NULL DEFAULT '',
 content_hash TEXT NOT NULL UNIQUE, meta_json TEXT NOT NULL DEFAULT '{}',
 created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS chunks(
 id INTEGER PRIMARY KEY AUTOINCREMENT, document_id INTEGER REFERENCES documents(id),
 episode_id INTEGER REFERENCES episodes(id), chunk_index INTEGER NOT NULL DEFAULT 0,
 text TEXT NOT NULL, token_est INTEGER NOT NULL DEFAULT 0,
 embedding BLOB, embedding_dim INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_chunks_doc ON chunks(document_id);
CREATE VIRTUAL TABLE IF NOT EXISTS chunks_fts USING fts5(
 text, content='chunks', content_rowid='id', tokenize='porter unicode61');
CREATE TRIGGER IF NOT EXISTS chunks_ai AFTER INSERT ON chunks BEGIN
 INSERT INTO chunks_fts(rowid, text) VALUES (new.id, new.text); END;
CREATE TRIGGER IF NOT EXISTS chunks_ad AFTER DELETE ON chunks BEGIN
 INSERT INTO chunks_fts(chunks_fts, rowid, text) VALUES('delete', old.id, old.text); END;
CREATE TRIGGER IF NOT EXISTS chunks_au AFTER UPDATE ON chunks BEGIN
 INSERT INTO chunks_fts(chunks_fts, rowid, text) VALUES('delete', old.id, old.text);
 INSERT INTO chunks_fts(rowid, text) VALUES (new.id, new.text); END;
CREATE TABLE IF NOT EXISTS entities(
 id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL DEFAULT 'concept',
 name TEXT NOT NULL, norm_name TEXT NOT NULL, salience REAL NOT NULL DEFAULT 0.5,
 pinned INTEGER NOT NULL DEFAULT 0, access_count INTEGER NOT NULL DEFAULT 0,
 first_seen_at TEXT NOT NULL, last_seen_at TEXT NOT NULL,
 UNIQUE(kind, norm_name));
CREATE TABLE IF NOT EXISTS relations(
 id INTEGER PRIMARY KEY AUTOINCREMENT, subject_id INTEGER NOT NULL REFERENCES entities(id),
 predicate TEXT NOT NULL, object_entity_id INTEGER REFERENCES entities(id),
 object_text TEXT, confidence REAL NOT NULL DEFAULT 0.7,
 valid_from TEXT NOT NULL, invalidated_at TEXT,
 salience REAL NOT NULL DEFAULT 0.5, pinned INTEGER NOT NULL DEFAULT 0,
 access_count INTEGER NOT NULL DEFAULT 0, provenance_episode_id INTEGER REFERENCES episodes(id),
 provenance TEXT NOT NULL DEFAULT 'llm', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_rel_active ON relations(subject_id, predicate) WHERE invalidated_at IS NULL;
CREATE TABLE IF NOT EXISTS memory_events(
 id INTEGER PRIMARY KEY AUTOINCREMENT, relation_id INTEGER REFERENCES relations(id),
 entity_id INTEGER REFERENCES entities(id), event_type TEXT NOT NULL,
 detail_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS providers(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE,
 kind TEXT NOT NULL DEFAULT 'cloud', base_url TEXT NOT NULL,
 api_key TEXT NOT NULL DEFAULT '', models_json TEXT NOT NULL DEFAULT '[]',
 roles_json TEXT NOT NULL DEFAULT '["chat"]', enabled INTEGER NOT NULL DEFAULT 1,
 priority INTEGER NOT NULL DEFAULT 100, context_tokens INTEGER NOT NULL DEFAULT 8192,
 embedding_dim INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS jobs(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE,
 schedule_kind TEXT NOT NULL DEFAULT 'interval', schedule_expr TEXT NOT NULL,
 action TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
 last_run_at TEXT, next_run_at TEXT, last_status TEXT NOT NULL DEFAULT '',
 last_error TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS processes(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, pid INTEGER NOT NULL DEFAULT 0,
 command TEXT NOT NULL DEFAULT '', args_json TEXT NOT NULL DEFAULT '[]',
 status TEXT NOT NULL DEFAULT 'stopped', started_at TEXT, exited_at TEXT,
 exit_code INTEGER, log_path TEXT NOT NULL DEFAULT '', restart_policy TEXT NOT NULL DEFAULT 'never',
 restart_count INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS cartridges(
 id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT NOT NULL UNIQUE, title TEXT NOT NULL DEFAULT '',
 enabled INTEGER NOT NULL DEFAULT 1, chunk_count INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'ok', mounted_at TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value_json TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS consolidation_cursor(
 session_id INTEGER PRIMARY KEY REFERENCES sessions(id),
 last_episode_id INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS schema_version(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
INSERT OR IGNORE INTO schema_version(version, applied_at) VALUES (1, datetime('now'));
`

// schemaV3 — additive tables for the v3 autonomy/platform tiers. Applied on
// every boot (IF NOT EXISTS everywhere), so upgrades need no data migration:
// automations + firings, notifications inbox, persistent agent runs, MCP
// servers, append-only audit log, message lineage, sensitivity flags.
const schemaV3 = `
CREATE TABLE IF NOT EXISTS automations(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE,
 trigger_kind TEXT NOT NULL DEFAULT 'interval', trigger_expr TEXT NOT NULL DEFAULT '',
 action TEXT NOT NULL, action_payload TEXT NOT NULL DEFAULT '{}',
 enabled INTEGER NOT NULL DEFAULT 1, last_fire_at TEXT, next_fire_at TEXT,
 last_status TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS automation_fires(
 id INTEGER PRIMARY KEY AUTOINCREMENT, automation_id INTEGER NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
 fired_at TEXT NOT NULL, status TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS idx_fires_auto ON automation_fires(automation_id, id DESC);
CREATE TABLE IF NOT EXISTS notifications(
 id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL DEFAULT '',
 body TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT 'info',
 read INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS agent_runs(
 id TEXT PRIMARY KEY, goal TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'planning',
 started_at TEXT NOT NULL, finished_at TEXT, error TEXT NOT NULL DEFAULT '',
 source TEXT NOT NULL DEFAULT 'user');
CREATE TABLE IF NOT EXISTS agent_steps(
 run_id TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
 idx INTEGER NOT NULL, tool TEXT NOT NULL DEFAULT '', args_json TEXT NOT NULL DEFAULT '{}',
 output TEXT NOT NULL DEFAULT '', err TEXT NOT NULL DEFAULT '', success INTEGER NOT NULL DEFAULT 0,
 at TEXT NOT NULL, PRIMARY KEY(run_id, idx));
CREATE TABLE IF NOT EXISTS mcp_servers(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE,
 transport TEXT NOT NULL DEFAULT 'stdio', command TEXT NOT NULL DEFAULT '', args_json TEXT NOT NULL DEFAULT '[]',
 url TEXT NOT NULL DEFAULT '', env_json TEXT NOT NULL DEFAULT '{}', enabled INTEGER NOT NULL DEFAULT 1,
 status TEXT NOT NULL DEFAULT 'stopped', last_error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS audit_log(
 id INTEGER PRIMARY KEY AUTOINCREMENT, actor TEXT NOT NULL DEFAULT 'ui',
 action TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_log(id DESC);
CREATE TABLE IF NOT EXISTS skills(
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, goal TEXT NOT NULL DEFAULT '',
 steps_json TEXT NOT NULL DEFAULT '[]', run_count INTEGER NOT NULL DEFAULT 0,
 success_count INTEGER NOT NULL DEFAULT 0, last_run_at TEXT, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS attachments(
 id INTEGER PRIMARY KEY AUTOINCREMENT, episode_id INTEGER REFERENCES episodes(id),
 session_id INTEGER NOT NULL DEFAULT 0, filename TEXT NOT NULL DEFAULT '',
 media_type TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT 'file',
 size_bytes INTEGER NOT NULL DEFAULT 0, sha256 TEXT NOT NULL DEFAULT '',
 path TEXT NOT NULL DEFAULT '', extracted_text TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_attachments_episode ON attachments(episode_id);
CREATE INDEX IF NOT EXISTS idx_attachments_session ON attachments(session_id);
`

func (d *DB) migrate() error {
	if _, err := d.sql.Exec(schemaV1); err != nil {
		return fmt.Errorf("migrate v1: %w", err)
	}
	if _, err := d.sql.Exec(schemaV3); err != nil {
		return fmt.Errorf("migrate v3: %w", err)
	}
	// Additive columns (guarded; duplicate-column errors are expected on re-boot).
	for _, ddl := range []string{
		`ALTER TABLE episodes ADD COLUMN parent_episode_id INTEGER`,
		`ALTER TABLE episodes ADD COLUMN sensitivity INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE chunks ADD COLUMN embedding_tag TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE providers ADD COLUMN keys_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE providers ADD COLUMN price_in REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE providers ADD COLUMN price_out REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE episodes ADD COLUMN attachments_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE episodes ADD COLUMN blocks_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE entities ADD COLUMN embedding BLOB`,
		`ALTER TABLE entities ADD COLUMN embedding_tag TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE relations ADD COLUMN embedding BLOB`,
		`ALTER TABLE relations ADD COLUMN embedding_tag TEXT NOT NULL DEFAULT ''`,
		// v4.0: run tree (subagents), clarity on tx time is created_at; explicit tx_valid_from kept for bitemporal reads (Stage C fills it)
		`ALTER TABLE agent_runs ADD COLUMN parent_run_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_runs ADD COLUMN depth INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_runs ADD COLUMN role TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE relations ADD COLUMN tx_valid_from TEXT NOT NULL DEFAULT ''`,
		// Cronos Stage 4 RAG split: memory vs knowledge stores + rich tags.
		// store_kind: memory (episodes/user material) | knowledge (reference).
		`ALTER TABLE chunks ADD COLUMN store_kind TEXT NOT NULL DEFAULT 'memory'`,
		`ALTER TABLE chunks ADD COLUMN tags_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE documents ADD COLUMN store_kind TEXT NOT NULL DEFAULT 'knowledge'`,
		`ALTER TABLE documents ADD COLUMN tags_json TEXT NOT NULL DEFAULT '[]'`,
		// Cronos Stage 10 skill lifecycle: provenance + sandbox → permanent promotion.
		`ALTER TABLE skills ADD COLUMN source_run_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE skills ADD COLUMN capabilities_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE skills ADD COLUMN state TEXT NOT NULL DEFAULT 'permanent'`,
	} {
		if _, err := d.sql.Exec(ddl); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return fmt.Errorf("migrate column: %s: %w", ddl, err)
		}
	}
	if err := d.ensureTasksSchema(); err != nil {
		return fmt.Errorf("migrate tasks: %w", err)
	}
	if err := d.ensureDeviceSchema(); err != nil {
		return fmt.Errorf("migrate device: %w", err)
	}
	if err := d.ensureTrustSchema(); err != nil {
		return fmt.Errorf("migrate trust: %w", err)
	}
	if err := d.ensureScreenSchema(); err != nil {
		return fmt.Errorf("migrate screen: %w", err)
	}
	if err := d.ensureNudgeSchema(); err != nil {
		return fmt.Errorf("migrate nudges: %w", err)
	}
	_ = d.BackfillTxValidFrom()
	_ = d.BackfillRAGStores()
	if err := d.ensureDecisionsSchema(); err != nil {
		return fmt.Errorf("migrate decisions: %w", err)
	}
	if err := d.ensureCredentialsSchema(); err != nil {
		return fmt.Errorf("migrate credentials: %w", err)
	}
	_ = d.ensureProactiveSchema()
	// Final UI pass: episode reactions (tapbacks) — device-local feedback
	// signals. Additive IF NOT EXISTS; old DBs upgrade on boot.
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS episode_reactions(
 episode_id INTEGER PRIMARY KEY REFERENCES episodes(id) ON DELETE CASCADE,
 reaction TEXT NOT NULL, created_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("migrate reactions: %w", err)
	}
	_, _ = d.sql.Exec(`INSERT OR IGNORE INTO schema_version(version, applied_at) VALUES (4, datetime('now'))`)
	_, _ = d.sql.Exec(`INSERT OR IGNORE INTO schema_version(version, applied_at) VALUES (5, datetime('now'))`)
	return nil
}

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// ---------- Sessions & Episodes ----------

// Session is a chat conversation.
type Session struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	ProviderMode string `json:"provider_mode"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// CreateSession inserts a session.
func (d *DB) CreateSession(title, mode string) (*Session, error) {
	now := ts(d.now())
	if mode == "" {
		mode = "auto_hybrid"
	}
	r, err := d.sql.Exec(`INSERT INTO sessions(title,provider_mode,created_at,updated_at) VALUES(?,?,?,?)`, title, mode, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	return &Session{ID: id, Title: title, ProviderMode: mode, CreatedAt: now, UpdatedAt: now}, nil
}

// DeleteSession removes a conversation and its episodes/chunks in one
// transaction (Cronos facade tools). Returns an error when the session
// does not exist so callers never report a silent success.
func (d *DB) DeleteSession(id int64) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM chunks WHERE episode_id IN (SELECT id FROM episodes WHERE session_id=?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM episodes WHERE session_id=?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM sessions WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("session #%d not found", id)
	}
	return tx.Commit()
}

// GetEpisode returns one episode by id.
func (d *DB) GetEpisode(id int64) (Episode, bool, error) {
	var e Episode
	err := d.sql.QueryRow(`SELECT id,session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at,parent_id,attachments_json,blocks_json FROM episodes WHERE id=?`, id).Scan(
		&e.ID, &e.SessionID, &e.Role, &e.Content, &e.Provider, &e.Model, &e.LatencyMs, &e.TokensIn, &e.TokensOut, &e.ToolCallsJSON, &e.ContextTraceJSON, &e.TagsJSON, &e.CreatedAt, &e.ParentID, &e.AttachmentsJSON, &e.BlocksJSON)
	if err != nil {
		if err == sql.ErrNoRows {
			return Episode{}, false, nil
		}
		return Episode{}, false, err
	}
	return e, true, nil
}

// DeleteEpisode removes one episode and its linked chunks.
func (d *DB) DeleteEpisode(id int64) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM chunks WHERE episode_id=?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM episodes WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("episode #%d not found", id)
	}
	return tx.Commit()
}

// ListSessions returns sessions newest first.
func (d *DB) ListSessions(limit int) ([]Session, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT id,title,provider_mode,created_at,updated_at FROM sessions ORDER BY updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.ID, &s.Title, &s.ProviderMode, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Episode is one turn (user/assistant/tool/system).
type Episode struct {
	ID               int64  `json:"id"`
	SessionID        int64  `json:"session_id"`
	Role             string `json:"role"`
	Content          string `json:"content"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	LatencyMs        int64  `json:"latency_ms"`
	TokensIn         int    `json:"tokens_in"`
	TokensOut        int    `json:"tokens_out"`
	ToolCallsJSON    string `json:"tool_calls_json"`
	ContextTraceJSON string `json:"context_trace_json"`
	TagsJSON         string `json:"tags_json"`
	CreatedAt        string `json:"created_at"`
	// Lineage + attachments (Tier 2).
	ParentID        int64  `json:"parent_id,omitempty"`
	AttachmentsJSON string `json:"attachments_json,omitempty"`
	BlocksJSON      string `json:"blocks_json,omitempty"`
	// Reaction (final UI pass): the user's tapback on this episode, if any.
	// Filled by list readers (RecentEpisodes/ListEpisodes) via LEFT JOIN;
	// empty string = no reaction. Stored in episode_reactions.
	Reaction string `json:"reaction,omitempty"`
}

// AppendEpisode persists a turn and touches the session.
func (d *DB) AppendEpisode(e *Episode) error {
	if e.CreatedAt == "" {
		e.CreatedAt = ts(d.now())
	}
	if e.ToolCallsJSON == "" {
		e.ToolCallsJSON = "[]"
	}
	if e.ContextTraceJSON == "" {
		e.ContextTraceJSON = "{}"
	}
	if e.TagsJSON == "" {
		e.TagsJSON = "[]"
	}
	r, err := d.sql.Exec(`INSERT INTO episodes(session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, e.SessionID, e.Role, e.Content, e.Provider, e.Model, e.LatencyMs, e.TokensIn, e.TokensOut, e.ToolCallsJSON, e.ContextTraceJSON, e.TagsJSON, e.CreatedAt)
	if err != nil {
		return err
	}
	e.ID, _ = r.LastInsertId()
	_, _ = d.sql.Exec(`UPDATE sessions SET updated_at=? WHERE id=?`, e.CreatedAt, e.SessionID)
	return nil
}

// RecentEpisodes returns the last N episodes of a session (oldest→newest).
func (d *DB) RecentEpisodes(sessionID int64, n int) ([]Episode, error) {
	if n <= 0 {
		n = 20
	}
	rows, err := d.sql.Query(`SELECT id,session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at,parent_episode_id,COALESCE(attachments_json,'[]'),COALESCE(blocks_json,'[]')
	 FROM episodes WHERE session_id=? ORDER BY id DESC LIMIT ?`, sessionID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rev []Episode
	for rows.Next() {
		var e Episode
		var parent *int64
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Role, &e.Content, &e.Provider, &e.Model, &e.LatencyMs, &e.TokensIn, &e.TokensOut, &e.ToolCallsJSON, &e.ContextTraceJSON, &e.TagsJSON, &e.CreatedAt, &parent, &e.AttachmentsJSON, &e.BlocksJSON); err != nil {
			return nil, err
		}
		if parent != nil {
			e.ParentID = *parent
		}
		rev = append(rev, e)
	}
	out := make([]Episode, 0, len(rev))
	for i := len(rev) - 1; i >= 0; i-- {
		out = append(out, rev[i])
	}
	if reacts, err := d.ListReactions(sessionID); err == nil {
		for i := range out {
			if r, ok := reacts[out[i].ID]; ok {
				out[i].Reaction = r
			}
		}
	}
	return out, rows.Err()
}

// EpisodesAfter returns episodes with id > afterID (consolidator cursor), capped.
func (d *DB) EpisodesAfter(sessionID, afterID int64, limit int) ([]Episode, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := d.sql.Query(`SELECT id,session_id,role,content,provider,model,latency_ms,tokens_in,tokens_out,tool_calls_json,context_trace_json,tags_json,created_at,parent_episode_id,COALESCE(attachments_json,'[]'),COALESCE(blocks_json,'[]')
	 FROM episodes WHERE session_id=? AND id>? ORDER BY id ASC LIMIT ?`, sessionID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Episode
	for rows.Next() {
		var e Episode
		var parent *int64
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Role, &e.Content, &e.Provider, &e.Model, &e.LatencyMs, &e.TokensIn, &e.TokensOut, &e.ToolCallsJSON, &e.ContextTraceJSON, &e.TagsJSON, &e.CreatedAt, &parent, &e.AttachmentsJSON, &e.BlocksJSON); err != nil {
			return nil, err
		}
		if parent != nil {
			e.ParentID = *parent
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetRollingSummary returns (text, kind, ok).
func (d *DB) GetRollingSummary(sessionID int64) (string, string, bool) {
	var text, kind string
	err := d.sql.QueryRow(`SELECT summary_text,kind FROM rolling_summaries WHERE session_id=?`, sessionID).Scan(&text, &kind)
	if err != nil {
		return "", "", false
	}
	return text, kind, true
}

// SetRollingSummary upserts the rolling summary.
func (d *DB) SetRollingSummary(sessionID, upToID int64, text, kind string) error {
	_, err := d.sql.Exec(`INSERT INTO rolling_summaries(session_id,summary_text,up_to_episode_id,token_est,kind,updated_at)
	 VALUES(?,?,?,?,?,?) ON CONFLICT(session_id) DO UPDATE SET summary_text=excluded.summary_text,
	 up_to_episode_id=excluded.up_to_episode_id, token_est=excluded.token_est, kind=excluded.kind, updated_at=excluded.updated_at`,
		sessionID, text, upToID, EstTokens(text), kind, ts(d.now()))
	return err
}

// ConsolidationCursor returns the last consolidated episode id for a session.
func (d *DB) ConsolidationCursor(sessionID int64) int64 {
	var v int64
	_ = d.sql.QueryRow(`SELECT last_episode_id FROM consolidation_cursor WHERE session_id=?`, sessionID).Scan(&v)
	return v
}

// SetConsolidationCursor advances the cursor.
func (d *DB) SetConsolidationCursor(sessionID, episodeID int64) error {
	now := ts(d.now())
	_, err := d.sql.Exec(`INSERT INTO consolidation_cursor(session_id,last_episode_id,updated_at) VALUES(?,?,?)
	 ON CONFLICT(session_id) DO UPDATE SET last_episode_id=excluded.last_episode_id, updated_at=excluded.updated_at`, sessionID, episodeID, now)
	return err
}

// ---------- Documents & Chunks ----------

// Document is an ingested source.
type Document struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	SourceType string `json:"source_type"`
	SourceURI  string `json:"source_uri"`
	Hash       string `json:"content_hash"`
	MetaJSON   string `json:"meta_json"`
	CreatedAt  string `json:"created_at"`
}

// InsertDocument returns (doc, inserted). Duplicate hash ⇒ inserted=false.
func (d *DB) InsertDocument(title, sourceType, sourceURI, hash, metaJSON string) (*Document, bool, error) {
	doc := &Document{Title: title, SourceType: sourceType, SourceURI: sourceURI, Hash: hash, MetaJSON: metaJSON, CreatedAt: ts(d.now())}
	if metaJSON == "" {
		doc.MetaJSON = "{}"
	}
	r, err := d.sql.Exec(`INSERT OR IGNORE INTO documents(title,source_type,source_uri,content_hash,meta_json,created_at) VALUES(?,?,?,?,?,?)`,
		title, sourceType, sourceURI, hash, doc.MetaJSON, doc.CreatedAt)
	if err != nil {
		return nil, false, err
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		var id int64
		var ct string
		err := d.sql.QueryRow(`SELECT id,created_at FROM documents WHERE content_hash=?`, hash).Scan(&id, &ct)
		if err != nil {
			return nil, false, err
		}
		doc.ID, doc.CreatedAt = id, ct
		return doc, false, nil
	}
	doc.ID, _ = r.LastInsertId()
	return doc, true, nil
}

// InsertChunk stores one chunk with its embedding (nil allowed).
func (d *DB) InsertChunk(docID, episodeID int64, idx int, text string, emb []float32) (int64, error) {
	return d.InsertChunkTagged(docID, episodeID, idx, text, emb, "")
}

// InsertChunkTagged is InsertChunk with an embedding-model tag (e.g.
// "nomic-embed-text" or "hash384-v1"). The tag lets re-embed find stale
// vectors after a model swap; the ANN index absorbs the vector incrementally.
func (d *DB) InsertChunkTagged(docID, episodeID int64, idx int, text string, emb []float32, tag string) (int64, error) {
	var embVal any
	dim := 0
	if emb != nil {
		embVal = EncodeEmbedding(emb)
		dim = len(emb)
	}
	var docPtr, epPtr any
	if docID > 0 {
		docPtr = docID
	}
	if episodeID > 0 {
		epPtr = episodeID
	}
	r, err := d.sql.Exec(`INSERT INTO chunks(document_id,episode_id,chunk_index,text,token_est,embedding,embedding_dim,embedding_tag,created_at)
	 VALUES(?,?,?,?,?,?,?,?,?)`, docPtr, epPtr, idx, text, EstTokens(text), embVal, dim, tag, ts(d.now()))
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	if emb != nil {
		d.ANN().Add(id, emb)
	}
	return id, nil
}

// ---------- Hybrid search: FTS5 BM25 + cosine, RRF ----------

// Store kinds for the Cronos RAG split (Stage 4).
const (
	StoreMemory    = "memory"
	StoreKnowledge = "knowledge"
)

// Hit is one fused retrieval result.
type Hit struct {
	ChunkID      int64    `json:"chunk_id"`
	Text         string   `json:"text"`
	DocumentID   int64    `json:"document_id,omitempty"`
	EpisodeID    int64    `json:"episode_id,omitempty"`
	AttachmentID int64    `json:"attachment_id,omitempty"`
	Source       string   `json:"source"`               // vault | cartridge title
	StoreKind    string   `json:"store_kind,omitempty"` // memory|knowledge
	Title        string   `json:"title,omitempty"`      // session/document title
	Tags         []string `json:"tags,omitempty"`
	BM25Rank     int      `json:"bm25_rank,omitempty"`
	VectorRank   int      `json:"vector_rank,omitempty"`
	RRFScore     float64  `json:"rrf_score"`
	EmbeddingTag string   `json:"embedding_tag,omitempty"`
}

// RRFK is the reciprocal-rank-fusion constant (Cormack et al.).
const RRFK = 60

// SearchParams tunes hybrid retrieval.
type SearchParams struct {
	Limit    int
	QueryVec []float32 // nil ⇒ lexical-only (BM25) list still produced
	BoostIDs map[int64]float64
	// ActiveTag (v3.9): when non-empty, vector candidates are restricted to
	// chunks embedded with this tag — mixing tags makes cosine meaningless.
	// BM25 results are unaffected; mismatched-tag chunks simply get no
	// vector rank. Empty ⇒ legacy behavior (all embedded chunks).
	ActiveTag string
	// CandK widens the per-leg candidate pool (0 ⇒ 50 default).
	CandK int
}

// HybridSearch fuses BM25 and dense cosine over the vault chunks.
// QueryVec nil ⇒ vector list is skipped (rank 0).
func (d *DB) HybridSearch(query string, p SearchParams) ([]Hit, error) {
	if p.Limit <= 0 {
		p.Limit = 8
	}
	cand := p.CandK
	if cand <= 0 {
		cand = 50
	}
	// --- BM25 list ---
	bm25Rank := map[int64]int{}
	chunkText := map[int64]string{}
	chunkDoc := map[int64]int64{}
	chunkEp := map[int64]int64{}
	embTag := map[int64]string{} // v3.9: populated per hit (was an unused stub)
	if strings.TrimSpace(query) != "" {
		ftsQ := fts5Query(query)
		rows, err := d.sql.Query(`SELECT c.id, c.text, COALESCE(c.document_id,0), COALESCE(c.episode_id,0)
		 FROM chunks_fts f JOIN chunks c ON c.id=f.rowid
		 WHERE chunks_fts MATCH ? ORDER BY bm25(chunks_fts) LIMIT ?`, ftsQ, cand)
		if err == nil {
			rank := 0
			for rows.Next() {
				rank++
				var id, doc, ep int64
				var text string
				if err := rows.Scan(&id, &text, &doc, &ep); err == nil {
					bm25Rank[id] = rank
					chunkText[id] = text
					chunkDoc[id] = doc
					chunkEp[id] = ep
				}
			}
			rows.Close()
		}
	}
	// --- Vector list (ANN IVF first, brute-force fallback inside) ---
	vecRank := map[int64]int{}
	if p.QueryVec != nil && len(p.QueryVec) > 0 {
		scored, err := d.vectorSearchANN(p.QueryVec, cand, p.ActiveTag)
		if err != nil {
			return nil, err
		}
		// Defensive second pass: drop any mismatched-tag survivors.
		if p.ActiveTag != "" {
			kept := scored[:0]
			for _, s := range scored {
				if s.tag == "" || s.tag == p.ActiveTag {
					kept = append(kept, s)
				}
			}
			scored = kept
		}
		for i, s := range scored {
			vecRank[s.id] = i + 1
			embTag[s.id] = s.tag
			if _, ok := chunkText[s.id]; !ok {
				chunkText[s.id] = s.text
				chunkDoc[s.id] = s.doc
				chunkEp[s.id] = s.ep
			}
		}
	}
	// --- RRF fusion ---
	ids := map[int64]struct{}{}
	for id := range bm25Rank {
		ids[id] = struct{}{}
	}
	for id := range vecRank {
		ids[id] = struct{}{}
	}
	var hits []Hit
	for id := range ids {
		score := 0.0
		if r, ok := bm25Rank[id]; ok {
			score += 1.0 / float64(RRFK+r)
		}
		if r, ok := vecRank[id]; ok {
			score += 1.0 / float64(RRFK+r)
		}
		if p.BoostIDs != nil {
			if b, ok := p.BoostIDs[id]; ok {
				score *= b
			}
		}
		hits = append(hits, Hit{ChunkID: id, Text: chunkText[id], DocumentID: chunkDoc[id], EpisodeID: chunkEp[id], Source: "vault", BM25Rank: bm25Rank[id], VectorRank: vecRank[id], RRFScore: score, EmbeddingTag: embTag[id]})
	}
	sortHits(hits)
	if len(hits) > p.Limit {
		hits = hits[:p.Limit]
	}
	d.decorateHits(hits)
	return hits, nil
}

type vecScore struct {
	id   int64
	text string
	doc  int64
	ep   int64
	cos  float64
	tag  string
}

func (d *DB) vectorScan(query []float32, topK int) ([]vecScore, error) {
	return d.vectorScanTag(query, topK, "")
}

// vectorScanTag is vectorScan restricted to one embedding_tag when non-empty.
func (d *DB) vectorScanTag(query []float32, topK int, tag string) ([]vecScore, error) {
	q := `SELECT id,text,COALESCE(document_id,0),COALESCE(episode_id,0),embedding,embedding_dim,COALESCE(embedding_tag,'') FROM chunks WHERE embedding IS NOT NULL`
	args := []any{}
	if tag != "" {
		q += ` AND COALESCE(embedding_tag,'')=?`
		args = append(args, tag)
	}
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	qn := norm32(query)
	if qn == 0 {
		return nil, nil
	}
	var all []vecScore
	for rows.Next() {
		var id, doc, ep int64
		var text, tag string
		var blob []byte
		var dim int
		if err := rows.Scan(&id, &text, &doc, &ep, &blob, &dim, &tag); err != nil {
			return nil, err
		}
		if dim != len(query) {
			continue
		}
		emb := DecodeEmbedding(blob)
		if len(emb) == 0 {
			continue
		}
		c := cosine32(query, emb)
		all = append(all, vecScore{id: id, text: text, doc: doc, ep: ep, cos: c, tag: tag})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// insertion sort topK (small K)
	for i := 1; i < len(all); i++ {
		for j := i; j > 0 && all[j].cos > all[j-1].cos; j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
		if topK > 0 && len(all) > topK*4 && i > topK*4 {
			break
		}
	}
	if len(all) > topK {
		all = all[:topK]
	}
	return all, nil
}

func sortHits(hits []Hit) {
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].RRFScore > hits[j-1].RRFScore; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
}

func fts5Query(q string) string {
	// OR the terms (recall-friendly; BM25 ranks). Quote each term.
	terms := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
	})
	if len(terms) == 0 {
		return `""`
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		if t != "" {
			quoted = append(quoted, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
		}
	}
	if len(quoted) == 0 {
		return `""`
	}
	return strings.Join(quoted, " OR ")
}

// ---------- Temporal graph ----------

// Entity is a graph node.
type Entity struct {
	ID          int64   `json:"id"`
	Kind        string  `json:"kind"`
	Name        string  `json:"name"`
	NormName    string  `json:"norm_name"`
	Salience    float64 `json:"salience"`
	Pinned      bool    `json:"pinned"`
	AccessCount int     `json:"access_count"`
	FirstSeenAt string  `json:"first_seen_at"`
	LastSeenAt  string  `json:"last_seen_at"`
	Effective   float64 `json:"effective_salience"`
}

// Relation is a directed temporal triple.
type Relation struct {
	ID                int64   `json:"id"`
	SubjectID         int64   `json:"subject_id"`
	Subject           string  `json:"subject"`
	Predicate         string  `json:"predicate"`
	ObjectEntityID    int64   `json:"object_entity_id,omitempty"`
	Object            string  `json:"object"`
	Confidence        float64 `json:"confidence"`
	ValidFrom         string  `json:"valid_from"`
	InvalidatedAt     string  `json:"invalidated_at,omitempty"`
	Salience          float64 `json:"salience"`
	Pinned            bool    `json:"pinned"`
	AccessCount       int     `json:"access_count"`
	ProvenanceEpisode int64   `json:"provenance_episode_id,omitempty"`
	Provenance        string  `json:"provenance"`
	CreatedAt         string  `json:"created_at"`
	UpdatedAtStr      string  `json:"updated_at,omitempty"`
	TxValidFrom       string  `json:"tx_valid_from,omitempty"`
	Effective         float64 `json:"effective_salience"`
}

func normKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}

// DecayLambdaDays is the salience decay rate (per day). Pinned items exempt.
const DecayLambdaDays = 0.02

// effectiveSalience (v3.9, spacing-aware): access reinforces — each access
// beyond the first discounts the elapsed days. Deterministic and pure:
//
//	eff = base * exp(-λ * days / (1 + 0.5*(accessCount-1)))  for accessCount≥1
//
// Untouched items (accessCount 0) decay at the base rate. Pinned ⇒ base.
func effectiveSalience(base float64, pinned bool, accessCount int, lastAccess time.Time, now time.Time) float64 {
	if pinned {
		return base
	}
	days := now.Sub(lastAccess).Hours() / 24.0
	if days < 0 {
		days = 0
	}
	div := 1.0
	if accessCount > 1 {
		div = 1.0 + 0.5*float64(accessCount-1)
	}
	return base * math.Exp(-DecayLambdaDays*days/div)
}

// ParseTS parses the store timestamp format (exported for API use).
func ParseTS(s string) time.Time {
	t, _ := time.Parse("2006-01-02T15:04:05Z", s)
	return t
}

// EnsureEntity upserts an entity and returns it.
func (d *DB) EnsureEntity(kind, name string) (*Entity, error) {
	if kind == "" {
		kind = "concept"
	}
	norm := normKey(name)
	now := ts(d.now())
	_, err := d.sql.Exec(`INSERT INTO entities(kind,name,norm_name,salience,first_seen_at,last_seen_at)
	 VALUES(?,?,?,?,?,?) ON CONFLICT(kind,norm_name) DO UPDATE SET last_seen_at=excluded.last_seen_at`,
		kind, name, norm, 0.5, now, now)
	if err != nil {
		return nil, err
	}
	e := &Entity{Kind: kind, Name: name, NormName: norm, Salience: 0.5, FirstSeenAt: now, LastSeenAt: now}
	err = d.sql.QueryRow(`SELECT id,name,salience,pinned,access_count,first_seen_at,last_seen_at FROM entities WHERE kind=? AND norm_name=?`, kind, norm).
		Scan(&e.ID, &e.Name, &e.Salience, &e.Pinned, &e.AccessCount, &e.FirstSeenAt, &e.LastSeenAt)
	if err != nil {
		return nil, err
	}
	e.Effective = effectiveSalience(e.Salience, e.Pinned, e.AccessCount, ParseTS(e.LastSeenAt), d.now())
	return e, nil
}

// SingleValuedPredicates: predicates where a new object supersedes the old.
var SingleValuedPredicates = map[string]bool{
	"listens_on_port": true, "version_is": true, "located_at": true,
	"uses_model": true, "endpoint_is": true, "prefers": true, "runs_on": true,
	"is_port": true, "port": true,
}

// UpsertRelation inserts/reinforces a triple with contradiction handling.
// Returns (relation, contradictedExistingID or 0).
func (d *DB) UpsertRelation(subjectName, predicate, objectText, kind string, confidence float64, provenanceEpisode int64, provenance string) (*Relation, int64, error) {
	subj, err := d.EnsureEntity(kind, subjectName)
	if err != nil {
		return nil, 0, err
	}
	now := ts(d.now())
	if confidence <= 0 || confidence > 1 {
		confidence = 0.7
	}
	if provenance == "" {
		provenance = "llm"
	}
	// Object entity (best-effort: only if object looks like a name, still store text).
	objEnt, _ := d.EnsureEntity("value", objectText)
	var contradicted int64

	// Exact duplicate active ⇒ reinforce.
	var dupID int64
	errDup := d.sql.QueryRow(`SELECT id FROM relations WHERE subject_id=? AND predicate=? AND object_text=? AND invalidated_at IS NULL`,
		subj.ID, predicate, objectText).Scan(&dupID)
	if errDup == nil {
		if _, err := d.sql.Exec(`UPDATE relations SET access_count=access_count+1, confidence=MIN(0.99,confidence+0.05), updated_at=? WHERE id=?`, now, dupID); err != nil {
			return nil, 0, err
		}
		d.logEvent(dupID, subj.ID, "reinforced", map[string]any{"via": provenance})
		rel, err := d.getRelation(dupID)
		return rel, 0, err
	}
	// Single-valued contradiction ⇒ invalidate old active edges.
	if SingleValuedPredicates[normKey(predicate)] {
		rows, err := d.sql.Query(`SELECT id FROM relations WHERE subject_id=? AND predicate=? AND invalidated_at IS NULL AND object_text<>?`, subj.ID, predicate, objectText)
		if err == nil {
			var oldIDs []int64
			for rows.Next() {
				var oid int64
				_ = rows.Scan(&oid)
				oldIDs = append(oldIDs, oid)
			}
			rows.Close()
			for _, oid := range oldIDs {
				if _, err := d.sql.Exec(`UPDATE relations SET invalidated_at=?, updated_at=? WHERE id=?`, now, now, oid); err == nil {
					d.logEvent(oid, subj.ID, "invalidated", map[string]any{"reason": "contradicted_by_new_fact", "new_object": objectText})
					contradicted = oid
				}
			}
		}
	}
	// provenanceEpisode 0 ⇒ NULL (no source episode, e.g. agent/manual facts);
	// inserting 0 raw would violate the episodes FK.
	var provEpVal any
	if provenanceEpisode > 0 {
		provEpVal = provenanceEpisode
	}
	r, err := d.sql.Exec(`INSERT INTO relations(subject_id,predicate,object_entity_id,object_text,confidence,valid_from,salience,provenance_episode_id,provenance,created_at,updated_at,tx_valid_from)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, subj.ID, predicate, objEnt.ID, objectText, confidence, now, 0.5, provEpVal, provenance, now, now, now)
	if err != nil {
		return nil, 0, err
	}
	relID, _ := r.LastInsertId()
	d.logEvent(relID, subj.ID, "created", map[string]any{"via": provenance, "contradicts": contradicted})
	rel, err := d.getRelation(relID)
	return rel, contradicted, err
}

func (d *DB) getRelation(id int64) (*Relation, error) {
	var r Relation
	var pin int
	var objEnt, provEp sql.NullInt64
	err := d.sql.QueryRow(`SELECT r.id,r.subject_id,s.name,r.predicate,COALESCE(r.object_entity_id,0),COALESCE(r.object_text,''),
	 r.confidence,r.valid_from,COALESCE(r.invalidated_at,''),r.salience,r.pinned,r.access_count,
	 COALESCE(r.provenance_episode_id,0),r.provenance,r.created_at
	 FROM relations r JOIN entities s ON s.id=r.subject_id WHERE r.id=?`, id).
		Scan(&r.ID, &r.SubjectID, &r.Subject, &r.Predicate, &objEnt, &r.Object, &r.Confidence, &r.ValidFrom, &r.InvalidatedAt, &r.Salience, &pin, &r.AccessCount, &provEp, &r.Provenance, &r.CreatedAt)
	_ = objEnt
	_ = provEp
	if err != nil {
		return nil, err
	}
	r.Pinned = pin != 0
	r.Effective = effectiveSalience(r.Salience, r.Pinned, r.AccessCount, r.UpdatedAt(), d.now())
	return &r, nil
}

// UpdatedAt helper (uses CreatedAt fallback when UpdatedAt not tracked on read).
func (r *Relation) UpdatedAt() time.Time { return ParseTS(r.CreatedAt) }

// UpdatedAtCompat returns the stored updated_at string when present, else created_at.
func (r *Relation) UpdatedAtCompat() string {
	if r.UpdatedAtStr != "" {
		return r.UpdatedAtStr
	}
	return r.CreatedAt
}

// StaleFactsForConfirmation returns active, unpinned, high-salience facts
// whose last access is old (v4 proactive stale-fact trigger). Order:
// stalest first.
func (d *DB) StaleFactsForConfirmation(limit int) ([]Relation, error) {
	if limit <= 0 || limit > 50 {
		limit = 5
	}
	cutoff := ts(d.now().Add(-90 * 24 * time.Hour))
	rows, err := d.sql.Query(`SELECT r.id,r.subject_id,s.name,r.predicate,COALESCE(r.object_entity_id,0),COALESCE(r.object_text,''),
		r.confidence,r.valid_from,COALESCE(r.invalidated_at,''),r.salience,r.pinned,r.access_count,
		COALESCE(r.provenance_episode_id,0),r.provenance,r.created_at,COALESCE(r.updated_at,'')
		FROM relations r JOIN entities s ON s.id=r.subject_id
		WHERE r.invalidated_at IS NULL AND r.pinned=0 AND r.salience>=0.6
		  AND COALESCE(NULLIF(r.updated_at,''),r.created_at) < ?
		ORDER BY COALESCE(NULLIF(r.updated_at,''),r.created_at) ASC LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Relation
	for rows.Next() {
		var r Relation
		var pin int
		var objEnt, provEp sql.NullInt64
		if err := rows.Scan(&r.ID, &r.SubjectID, &r.Subject, &r.Predicate, &objEnt, &r.Object, &r.Confidence, &r.ValidFrom, &r.InvalidatedAt, &r.Salience, &pin, &r.AccessCount, &provEp, &r.Provenance, &r.CreatedAt, &r.UpdatedAtStr); err != nil {
			return nil, err
		}
		r.Pinned = pin != 0
		r.Effective = effectiveSalience(r.Salience, r.Pinned, r.AccessCount, ParseTS(r.UpdatedAtCompat()), d.now())
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) logEvent(relID, entID int64, typ string, detail map[string]any) {
	// v3.9: entity_id=0 violates the FK (insert silently failed). Resolve
	// the relation's subject entity when callers pass 0.
	if entID == 0 && relID > 0 {
		var subj int64
		if err := d.sql.QueryRow(`SELECT subject_id FROM relations WHERE id=?`, relID).Scan(&subj); err == nil && subj > 0 {
			entID = subj
		}
	}
	// detail serialized minimally by caller-friendly JSON via helper in util.
	_, _ = d.sql.Exec(`INSERT INTO memory_events(relation_id,entity_id,event_type,detail_json,created_at) VALUES(?,?,?,?,?)`,
		relID, entID, typ, jsonDetail(detail), ts(d.now()))
}

// TouchRelation increments access + refresh (reinforcement on use).
func (d *DB) TouchRelation(id int64) error {
	_, err := d.sql.Exec(`UPDATE relations SET access_count=access_count+1, updated_at=? WHERE id=?`, ts(d.now()), id)
	return err
}

// ListRelations returns active (or all if includeInactive) relations.
func (d *DB) ListRelations(limit int, includeInactive bool) ([]Relation, error) {
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT r.id,r.subject_id,s.name,r.predicate,COALESCE(r.object_entity_id,0),COALESCE(r.object_text,''),
	 r.confidence,r.valid_from,COALESCE(r.invalidated_at,''),r.salience,r.pinned,r.access_count,
	 COALESCE(r.provenance_episode_id,0),r.provenance,r.created_at
	 FROM relations r JOIN entities s ON s.id=r.subject_id`
	if !includeInactive {
		q += ` WHERE r.invalidated_at IS NULL`
	}
	q += ` ORDER BY r.updated_at DESC, r.id DESC LIMIT ?`
	rows, err := d.sql.Query(q, limit)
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

// SetRelationPinned toggles pin.
func (d *DB) SetRelationPinned(id int64, pinned bool) error {
	v := 0
	if pinned {
		v = 1
	}
	_, err := d.sql.Exec(`UPDATE relations SET pinned=?, updated_at=? WHERE id=?`, v, ts(d.now()), id)
	if err == nil {
		typ := "unpinned"
		if pinned {
			typ = "pinned"
		}
		d.logEvent(id, 0, typ, map[string]any{})
	}
	return err
}

// ForgetSubject invalidates all ACTIVE relations for a subject (v4
// memory_forget tool). History is retained via memory_events (audited,
// supersession-style) — nothing is hard-deleted. Collect-then-process
// (single-connection SQLite: never nest queries inside an open rows loop).
func (d *DB) ForgetSubject(subject string) (int64, error) {
	rows, err := d.sql.Query(`SELECT r.id FROM relations r JOIN entities e ON e.id=r.subject_id
		WHERE e.norm_name=? AND r.invalidated_at IS NULL`, strings.ToLower(strings.TrimSpace(subject)))
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	now := ts(d.now())
	var n int64
	for _, id := range ids {
		res, err := d.sql.Exec(`UPDATE relations SET invalidated_at=?, updated_at=? WHERE id=? AND invalidated_at IS NULL`, now, now, id)
		if err != nil {
			return n, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n += c
			d.logEvent(id, 0, "invalidated", map[string]any{"reason": "memory_forget", "subject": subject})
		}
	}
	return n, nil
}

// InvalidateRelation manually invalidates a relation.
func (d *DB) InvalidateRelation(id int64) error {
	now := ts(d.now())
	_, err := d.sql.Exec(`UPDATE relations SET invalidated_at=?, updated_at=? WHERE id=? AND invalidated_at IS NULL`, now, now, id)
	if err == nil {
		d.logEvent(id, 0, "invalidated", map[string]any{"reason": "manual"})
	}
	return err
}

// DeleteRelation hard-deletes (user explicit delete).
func (d *DB) DeleteRelation(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM relations WHERE id=?`, id)
	return err
}

// ListEntities returns entities ordered by salience.
func (d *DB) ListEntities(limit int) ([]Entity, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := d.sql.Query(`SELECT id,kind,name,norm_name,salience,pinned,access_count,first_seen_at,last_seen_at FROM entities ORDER BY salience DESC, access_count DESC LIMIT ?`, limit)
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

// DecayPass materializes decay events for relations whose effective salience
// fell below 10% of stored (active, unpinned, and committed only —
// provenance "llm"/"user" or confidence ≥ 0.5; heuristic/uncommitted
// proposals are never faded by the pass, only logged once here when they
// cross the threshold). Idempotent: a relation that already has a decayed
// event since its last touch is not re-logged. Last-access = MAX(updated_at,
// created_at) via COALESCE, with spacing-aware effectiveSalience.
func (d *DB) DecayPass() (int, error) {
	rows, err := d.sql.Query(`SELECT r.id, r.subject_id, r.salience, r.access_count, r.confidence, r.provenance,
		COALESCE(NULLIF(r.updated_at,''), r.created_at) AS last_access
		FROM relations r
		WHERE r.invalidated_at IS NULL AND r.pinned=0`)
	if err != nil {
		return 0, err
	}
	// Collect first, close rows, THEN run nested queries — SQLite via
	// database/sql with a single connection deadlocks if a second query
	// runs while rows are open (found by TestDecayIdempotentProvenance39).
	type cand struct {
		id, subj   int64
		sal, conf  float64
		access     int
		prov, last string
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.id, &c.subj, &c.sal, &c.access, &c.conf, &c.prov, &c.last); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rerr := rows.Err()
	rows.Close()
	if rerr != nil {
		return 0, rerr
	}
	count := 0
	now := d.now()
	for _, c := range cands {
		committed := c.prov == "llm" || c.prov == "user" || c.conf >= 0.5
		if !committed {
			continue
		}
		eff := effectiveSalience(c.sal, false, c.access, ParseTS(c.last), now)
		if !(eff < c.sal*0.10 && c.sal > 0.01) {
			continue
		}
		// Idempotency: already decayed since last touch ⇒ skip.
		var prev int
		_ = d.sql.QueryRow(`SELECT COUNT(*) FROM memory_events WHERE relation_id=? AND event_type='decayed' AND created_at>=?`, c.id, c.last).Scan(&prev)
		if prev > 0 {
			continue
		}
		// NOTE: entity_id must be the real subject entity — 0 violates the
		// FK and logEvent swallows the error (v3.9 fix).
		d.logEvent(c.id, c.subj, "decayed", map[string]any{"effective": eff, "access_count": c.access})
		count++
	}
	return count, nil
}

// ---------- Providers ----------

// Provider is an inference endpoint registration.
type Provider struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	BaseURL       string   `json:"base_url"`
	APIKey        string   `json:"-"`
	Models        []string `json:"models"`
	Roles         []string `json:"roles"`
	Enabled       bool     `json:"enabled"`
	Priority      int      `json:"priority"`
	ContextTokens int      `json:"context_tokens"`
	EmbeddingDim  int      `json:"embedding_dim"`
	CreatedAt     string   `json:"created_at"`
}

// MaskedKey renders sk-…last4 for UI (never the full key).
func (p Provider) MaskedKey() string {
	k := p.APIKey
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return "••••"
	}
	return k[:3] + "…*" + k[len(k)-2:]
}

// ListProviders returns providers in priority order.
func (d *DB) ListProviders() ([]Provider, error) {
	rows, err := d.sql.Query(`SELECT id,name,kind,base_url,api_key,models_json,roles_json,enabled,priority,context_tokens,embedding_dim,created_at FROM providers ORDER BY priority ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		var p Provider
		var en int
		var modelsJ, rolesJ string
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.APIKey, &modelsJ, &rolesJ, &en, &p.Priority, &p.ContextTokens, &p.EmbeddingDim, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Enabled = en != 0
		p.Models = parseStrList(modelsJ)
		p.Roles = parseStrList(rolesJ)
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertProvider inserts or updates by name.
func (d *DB) UpsertProvider(p Provider) (*Provider, error) {
	modelsJ := strListJSON(p.Models)
	rolesJ := strListJSON(p.Roles)
	if p.Kind == "" {
		p.Kind = "cloud"
	}
	if p.ContextTokens <= 0 {
		p.ContextTokens = 8192
	}
	en := 0
	if p.Enabled {
		en = 1
	}
	now := ts(d.now())
	_, err := d.sql.Exec(`INSERT INTO providers(name,kind,base_url,api_key,models_json,roles_json,enabled,priority,context_tokens,embedding_dim,created_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?)
	 ON CONFLICT(name) DO UPDATE SET kind=excluded.kind,base_url=excluded.base_url,
	 api_key=CASE WHEN excluded.api_key<>'' THEN excluded.api_key ELSE providers.api_key END,
	 models_json=excluded.models_json,roles_json=excluded.roles_json,enabled=excluded.enabled,
	 priority=excluded.priority,context_tokens=excluded.context_tokens,embedding_dim=excluded.embedding_dim`,
		p.Name, p.Kind, p.BaseURL, p.APIKey, modelsJ, rolesJ, en, p.Priority, p.ContextTokens, p.EmbeddingDim, now)
	if err != nil {
		return nil, err
	}
	// preserve existing key when update sent blank
	if p.APIKey == "" {
		var existing string
		_ = d.sql.QueryRow(`SELECT api_key FROM providers WHERE name=?`, p.Name).Scan(&existing)
		p.APIKey = existing
	}
	var id int64
	_ = d.sql.QueryRow(`SELECT id FROM providers WHERE name=?`, p.Name).Scan(&id)
	p.ID = id
	p.CreatedAt = now
	return &p, nil
}

// DeleteProvider removes by id.
func (d *DB) DeleteProvider(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM providers WHERE id=?`, id)
	return err
}

// GetSetting / SetSetting helpers.
func (d *DB) GetSetting(key string) (string, bool) {
	var v string
	err := d.sql.QueryRow(`SELECT value_json FROM settings WHERE key=?`, key).Scan(&v)
	if err != nil {
		return "", false
	}
	return v, true
}

func (d *DB) SetSetting(key, jsonVal string) error {
	_, err := d.sql.Exec(`INSERT INTO settings(key,value_json) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, key, jsonVal)
	return err
}

// GetSettingBool reads a JSON boolean setting (Cronos trust/mode toggles).
// A missing key returns def; shell-trimmed legacy values ("1", "true") are
// also accepted so toggles written by older builds keep working.
func (d *DB) GetSettingBool(key string, def bool) bool {
	v, ok := d.GetSetting(key)
	if !ok {
		return def
	}
	v = strings.TrimSpace(v)
	switch strings.ToLower(strings.Trim(v, "\" ")) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

// SetSettingBool persists a JSON boolean setting.
func (d *DB) SetSettingBool(key string, val bool) error {
	if val {
		return d.SetSetting(key, "true")
	}
	return d.SetSetting(key, "false")
}

// TrustGrants returns remembered tool+context grants (Cronos Stage 3/5):
// a JSON object keyed by scope strings ("github:write", "tool:shell_exec").
func (d *DB) TrustGrants() map[string]bool {
	out := map[string]bool{}
	v, ok := d.GetSetting("cronos_trust_grants")
	if !ok || strings.TrimSpace(v) == "" {
		return out
	}
	var m map[string]bool
	if err := json.Unmarshal([]byte(v), &m); err == nil && m != nil {
		for k, val := range m {
			if val && strings.TrimSpace(k) != "" {
				out[k] = true
			}
		}
	}
	return out
}

// SetTrustGrants persists the grant map (revocation = key removal/false).
func (d *DB) SetTrustGrants(grants map[string]bool) error {
	b, err := json.Marshal(grants)
	if err != nil {
		return err
	}
	return d.SetSetting("cronos_trust_grants", string(b))
}

// GrantTrust records one remembered scope grant.
func (d *DB) GrantTrust(scope string) error {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return nil
	}
	g := d.TrustGrants()
	g[scope] = true
	return d.SetTrustGrants(g)
}

// RevokeTrust removes one remembered scope grant.
func (d *DB) RevokeTrust(scope string) error {
	scope = strings.TrimSpace(scope)
	g := d.TrustGrants()
	delete(g, scope)
	return d.SetTrustGrants(g)
}

// GetSettingString reads a trimmed string setting with a fallback.
func (d *DB) GetSettingString(key, def string) string {
	v, ok := d.GetSetting(key)
	if !ok {
		return def
	}
	v = strings.TrimSpace(strings.Trim(v, "\" "))
	if v == "" {
		return def
	}
	return v
}

// Stats returns quick vault counts.
func (d *DB) Stats() (map[string]int64, error) {
	out := map[string]int64{}
	for _, t := range []string{"sessions", "episodes", "chunks", "entities", "relations", "documents", "providers"} {
		var n int64
		if err := d.sql.QueryRow(`SELECT COUNT(*) FROM ` + t).Scan(&n); err == nil {
			out[t] = n
		}
	}
	var active int64
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM relations WHERE invalidated_at IS NULL`).Scan(&active); err == nil {
		out["active_relations"] = active
	}
	return out, nil
}

// ---------- pure helpers (also unit-tested) ----------

// EstTokens estimates tokens as ceil(bytes/4) — documented packer heuristic.
func EstTokens(s string) int {
	n := (len(s) + 3) / 4
	if n == 0 && s != "" {
		return 1
	}
	return n
}

// HashEmbedding is the deterministic offline fallback embedding (dim 384):
// hashed unigram+bigram TF, L2-normalized. Same input ⇒ same vector, always.
func HashEmbedding(text string) []float32 {
	const dim = 384
	vec := make([]float32, dim)
	toks := tokenizeWords(text)
	tf := map[string]float64{}
	for _, t := range toks {
		tf[t] += 1
	}
	for i := 0; i+1 < len(toks); i++ {
		tf[toks[i]+" "+toks[i+1]] += 0.5
	}
	for term, c := range tf {
		h := fnv1a(term)
		idx := int(h % dim)
		w := float32(1 + math.Log1p(c))
		vec[idx] += w
	}
	// L2 normalize
	var ss float64
	for _, v := range vec {
		ss += float64(v) * float64(v)
	}
	if ss == 0 {
		return vec
	}
	inv := float32(1 / math.Sqrt(ss))
	for i := range vec {
		vec[i] *= inv
	}
	return vec
}

func tokenizeWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
	})
}

func fnv1a(s string) uint64 {
	var h uint64 = 1469598103934665603
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

// EncodeEmbedding packs float32 LE into a BLOB.
func EncodeEmbedding(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

// DecodeEmbedding unpacks a BLOB.
func DecodeEmbedding(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func norm32(v []float32) float64 {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	return math.Sqrt(s)
}

func cosine32(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// ChunkText splits text into ~target-token windows with overlap (structure-aware
// callers pre-split; this is the universal fallback).
func ChunkText(text string, targetTokens, overlapTokens int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if targetTokens <= 0 {
		targetTokens = 800
	}
	if overlapTokens < 0 {
		overlapTokens = 120
	}
	// Work in runes; ~4 chars/token.
	maxChars := targetTokens * 4
	ovChars := overlapTokens * 4
	runes := []rune(text)
	var out []string
	for start := 0; start < len(runes); {
		end := start + maxChars
		if end >= len(runes) {
			out = append(out, strings.TrimSpace(string(runes[start:])))
			break
		}
		// Prefer breaking at last newline/space before end (after 50% point).
		cut := end
		for i := end; i > start+maxChars/2; i-- {
			if runes[i] == '\n' || runes[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, strings.TrimSpace(string(runes[start:cut])))
		start = cut - ovChars
		if start <= 0 {
			start = cut
		}
		if cut >= len(runes) {
			break
		}
	}
	// drop empties
	var clean []string
	for _, c := range out {
		if strings.TrimSpace(c) != "" {
			clean = append(clean, c)
		}
	}
	return clean
}

// parseStrList decodes a JSON string list (tolerant: empty/corrupt ⇒ nil).
func parseStrList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

// strListJSON encodes a string list as JSON (nil ⇒ "[]").
func strListJSON(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// jsonDetail serializes an event detail map (nil ⇒ "{}").
func jsonDetail(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

var _ = bytes.MinRead
