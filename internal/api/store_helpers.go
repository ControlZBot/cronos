package api

import (
	"database/sql"
	"encoding/json"
	"os/exec"

	_ "github.com/mattn/go-sqlite3"
)

// jsonString encodes a string as a JSON string value (settings store JSON).
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// lookPathErr is exec.LookPath with a friendlier error.
func lookPathErr(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	return p, nil
}

// validateStagedDB opens a candidate restore DB read-only and verifies it
// carries the cognos vault schema (settings + schema_version tables and a
// recorded schema version). Returns false for anything else.
func validateStagedDB(path string) bool {
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
	if err != nil {
		return false
	}
	defer db.Close()
	var name string
	err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='settings'`).Scan(&name)
	if err != nil || name != "settings" {
		return false
	}
	var v int
	err = db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&v)
	if err != nil || v < 1 {
		return false
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM episodes`).Scan(&n); err != nil {
		return false
	}
	return true
}
