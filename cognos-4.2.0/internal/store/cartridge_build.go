// Cartridge builder: export selected vault documents into a portable
// read-only SQLite cartridge (same chunks+FTS5 shape SearchCartridge reads),
// so a curated slice of memory can be shared/mounted elsewhere.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BuildCartridge writes a cartridge DB at outPath from the given document
// ids (empty ⇒ all documents). Returns chunk count + title.
func (d *DB) BuildCartridge(outPath, title string, docIDs []int64) (int, string, error) {
	if title == "" {
		title = "cognos cartridge"
	}
	dir := filepath.Dir(outPath)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return 0, "", err
		}
	}
	_ = os.Remove(outPath)
	cdb, err := sql.Open("sqlite3", outPath)
	if err != nil {
		return 0, "", err
	}
	defer cdb.Close()
	schema := `
CREATE TABLE chunks(id INTEGER PRIMARY KEY, text TEXT NOT NULL);
CREATE VIRTUAL TABLE chunks_fts USING fts5(text, content='chunks', content_rowid='id', tokenize='porter unicode61');
CREATE TRIGGER chunks_ai AFTER INSERT ON chunks BEGIN INSERT INTO chunks_fts(rowid, text) VALUES (new.id, new.text); END;
CREATE TABLE cartridge_meta(key TEXT PRIMARY KEY, value TEXT);
`
	if _, err := cdb.Exec(schema); err != nil {
		return 0, "", fmt.Errorf("cartridge schema: %w", err)
	}
	now := ts(d.now())
	_ = now

	// Gather source texts.
	var where string
	var args []any
	if len(docIDs) > 0 {
		ph := make([]string, len(docIDs))
		for i, id := range docIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		where = " WHERE document_id IN (" + strings.Join(ph, ",") + ")"
	}
	rows, err := d.sql.Query(`SELECT text FROM chunks`+where+` ORDER BY id`, args...)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	var texts []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err == nil {
			texts = append(texts, t)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	tx, err := cdb.Begin()
	if err != nil {
		return 0, "", err
	}
	stmt, err := tx.Prepare(`INSERT INTO chunks(text) VALUES(?)`)
	if err != nil {
		tx.Rollback()
		return 0, "", err
	}
	for _, t := range texts {
		if _, err := stmt.Exec(t); err != nil {
			stmt.Close()
			tx.Rollback()
			return 0, "", err
		}
	}
	stmt.Close()
	meta := map[string]string{
		"title": title, "built_at": now, "app": "cognos",
		"format": "1", "chunks": fmt.Sprintf("%d", len(texts)),
	}
	mstmt, err := tx.Prepare(`INSERT INTO cartridge_meta(key,value) VALUES(?,?)`)
	if err != nil {
		tx.Rollback()
		return 0, "", err
	}
	for k, v := range meta {
		_, _ = mstmt.Exec(k, v)
	}
	mstmt.Close()
	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	_ = os.Chmod(outPath, 0o644)
	if title == "cognos cartridge" && len(docIDs) == 1 {
		title = fmt.Sprintf("document %d", docIDs[0])
	}
	return len(texts), title, nil
}

// CartridgeMeta reads builder metadata (title/built_at/chunks) from a
// cartridge file; missing keys ⇒ empty strings.
func CartridgeMeta(path string) map[string]string {
	out := map[string]string{}
	cdb, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_query_only=1")
	if err != nil {
		return out
	}
	defer cdb.Close()
	rows, err := cdb.Query(`SELECT key,value FROM cartridge_meta`)
	if err != nil {
		// Legacy cartridge without meta: title from filename.
		out["title"] = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err == nil {
			out[k] = v
		}
	}
	return out
}

var _ = time.Now
