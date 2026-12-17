package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Cronos is the product identity. The legacy Cognos names remain readable
// during migration so an existing vault can be opened in place.
const (
	AppName       = "Cronos"
	AppID         = "cronos"
	LegacyAppName = "cognos"
	DBFileName    = "cronos.db"
	LegacyDBName  = "cognos.db"
	MigrationMark = ".cronos-migrated"
)

// EnvOrLegacy returns the Cronos spelling of an environment variable when
// present, otherwise the legacy Cognos spelling.
func EnvOrLegacy(cronosKey, legacyKey, def string) string {
	if v := os.Getenv(cronosKey); v != "" {
		return v
	}
	if v := os.Getenv(legacyKey); v != "" {
		return v
	}
	return def
}

// DBPathFor returns cronos.db in dataDir, falling back to an existing
// legacy cognos.db when the new file does not exist yet. This keeps the
// migration in-place: the SQLite file is never copied or rebuilt.
func DBPathFor(dataDir string) string {
	newPath := filepath.Join(dataDir, DBFileName)
	if _, err := os.Stat(newPath); err == nil {
		return newPath
	}
	legacyPath := filepath.Join(dataDir, LegacyDBName)
	if _, err := os.Stat(legacyPath); err == nil {
		return legacyPath
	}
	return newPath
}

// MigrateDataDir performs the idempotent, non-destructive parts of the
// Cognos -> Cronos data migration for a directory that already contains a
// legacy vault:
//
//   - cognos.db is left in place and DBPathFor points at it until the
//     daemon renames it (rename is deliberately deferred to a checkpoint
//     where SQLite is closed; see MigrateDBFile).
//   - A .cronos-migrated marker records that legacy settings keys have
//     been mirrored by the store layer.
//   - A legacy ~/.cognos home is aliased: if CRONOS_HOME/default home is
//     ~/.cronos and that directory does not exist but ~/.cognos does, the
//     resolver (DefaultHome) returns the legacy path so no data moves.
//
// The function is safe to call repeatedly and never deletes user data.
func MigrateDataDir(dataDir string) (migrated bool, err error) {
	if dataDir == "" {
		return false, nil
	}
	mark := filepath.Join(dataDir, MigrationMark)
	if _, err := os.Stat(mark); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return false, err
	}
	// Only mark when there is legacy material or the dir is brand new;
	// either way the marker records that Cronos settings have been
	// consulted. Content is informational and contains no secrets.
	body := "app=cronos\nlegacy=cognos\n"
	if err := os.WriteFile(mark, []byte(body), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// MigrateDBFile renames cognos.db -> cronos.db when the new name is free.
// It must be called while no SQLite handle is open. It is a no-op when
// cronos.db already exists or no legacy DB is present.
func MigrateDBFile(dataDir string) error {
	legacy := filepath.Join(dataDir, LegacyDBName)
	next := filepath.Join(dataDir, DBFileName)
	if _, err := os.Stat(next); err == nil {
		return nil
	}
	if _, err := os.Stat(legacy); err != nil {
		return nil
	}
	return os.Rename(legacy, next)
}

// DefaultHome resolves the default data home: CRONOS_HOME, then legacy
// COGNOS_HOME, then ~/.cronos, falling back to ~/.cognos when only the
// legacy directory exists (in-place upgrade on existing installs).
func DefaultHome() string {
	if v := os.Getenv("CRONOS_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("COGNOS_HOME"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "./data"
	}
	modern := filepath.Join(home, ".cronos")
	if _, err := os.Stat(modern); err == nil {
		return modern
	}
	legacy := filepath.Join(home, ".cognos")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return modern
}

// IsCronosEnv reports whether a key belongs to the current identity.
func IsCronosEnv(key string) bool {
	return strings.HasPrefix(key, "CRONOS_")
}
