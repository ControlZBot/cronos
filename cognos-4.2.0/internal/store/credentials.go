package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ---------- Cronos Stage 9: encrypted credential vault ----------
//
// Credentials (OAuth tokens, API keys for connectors, saved logins) live
// here — functionally retrievable when a task needs them, architecturally
// separate from Memory/Knowledge RAG:
//
//   - AES-256-GCM encrypted at rest with a master key file (0600) in the
//     data dir. On Android the file lives inside app-private storage;
//     wrapping that key with Android Keystore is the client-side step
//     (the daemon never sees a Keystore-wrapped blob unlock path — same
//     trust boundary as the daemon token file today).
//   - Plaintext is never written to settings, logs, traces, chunks, or
//     backups' manifest.json. Backups include the DB row ciphertexts but
//     NOT the master key file (documented: restore re-wraps or re-prompts).
//   - Retrieval requires an explicit call site (connector execution with
//     trust policy checked upstream). There is deliberately no
//     "search credentials" tool.

const credentialMasterFile = ".cronos-vault-key"

type credentialRow struct {
	Scope     string
	Kind      string // oauth_access|oauth_refresh|api_key|login_password|token
	Label     string
	CipherB64 string
	ExpiresAt string
}

// ensureCredentialsSchema creates the vault table (idempotent).
func (d *DB) ensureCredentialsSchema() error {
	_, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS credentials(
 scope TEXT NOT NULL, kind TEXT NOT NULL DEFAULT 'token',
 label TEXT NOT NULL DEFAULT '', cipher_b64 TEXT NOT NULL,
 expires_at TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 PRIMARY KEY(scope, kind));`)
	return err
}

func (d *DB) vaultKeyPath() string {
	// The key lives next to the DB file (annFile is persisted in the same
	// directory). App-private storage on Android; 0600 everywhere.
	if d.annFile != "" {
		return filepath.Join(filepath.Dir(d.annFile), credentialMasterFile)
	}
	return credentialMasterFile
}

func (d *DB) vaultKey() ([]byte, error) {
	path := d.vaultKeyPath()
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		key := make([]byte, 32)
		copy(key, b[:32])
		return key, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func vaultEncrypt(key []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ct), nil
}

func vaultDecrypt(key []byte, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("credential ciphertext corrupt")
	}
	pt, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("credential decrypt failed (key rotated?): %w", err)
	}
	return string(pt), nil
}

// PutCredential stores (or rotates) one secret. Plaintext exists only in
// memory for this call.
func (d *DB) PutCredential(scope, kind, label, plaintext, expiresAt string) error {
	scope = strings.TrimSpace(scope)
	kind = strings.TrimSpace(kind)
	if scope == "" || plaintext == "" {
		return fmt.Errorf("credential scope and value required")
	}
	if kind == "" {
		kind = "token"
	}
	key, err := d.vaultKey()
	if err != nil {
		return err
	}
	ct, err := vaultEncrypt(key, plaintext)
	if err != nil {
		return err
	}
	now := ts(d.now())
	_, err = d.sql.Exec(`INSERT INTO credentials(scope,kind,label,cipher_b64,expires_at,created_at,updated_at)
	 VALUES(?,?,?,?,?,?,?) ON CONFLICT(scope,kind) DO UPDATE SET label=excluded.label,
	 cipher_b64=excluded.cipher_b64, expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		scope, kind, label, ct, expiresAt, now, now)
	return err
}

// GetCredential decrypts one secret. Callers must apply trust policy
// first and must never log or return the plaintext to the model unless
// the connector execution itself needs it server-side.
func (d *DB) GetCredential(scope, kind string) (string, bool, error) {
	var ct string
	err := d.sql.QueryRow(`SELECT cipher_b64 FROM credentials WHERE scope=? AND kind=?`, scope, kind).Scan(&ct)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	key, err := d.vaultKey()
	if err != nil {
		return "", false, err
	}
	pt, err := vaultDecrypt(key, ct)
	if err != nil {
		return "", false, err
	}
	return pt, true, nil
}

// CredentialMeta lists vault entries without ciphertext (Trust panel).
type CredentialMeta struct {
	Scope     string `json:"scope"`
	Kind      string `json:"kind"`
	Label     string `json:"label,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	UpdatedAt string `json:"updated_at"`
}

func (d *DB) ListCredentialMeta() ([]CredentialMeta, error) {
	rows, err := d.sql.Query(`SELECT scope,kind,label,expires_at,updated_at FROM credentials ORDER BY scope,kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CredentialMeta
	for rows.Next() {
		var m CredentialMeta
		if err := rows.Scan(&m.Scope, &m.Kind, &m.Label, &m.ExpiresAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if out == nil {
		out = []CredentialMeta{}
	}
	return out, rows.Err()
}

// DeleteCredential removes one vault entry (revoke/reconnect flows).
func (d *DB) DeleteCredential(scope, kind string) error {
	_, err := d.sql.Exec(`DELETE FROM credentials WHERE scope=? AND kind=?`, scope, kind)
	return err
}

// DeleteCredentialsByScopePrefix removes a connector's secrets on revoke.
func (d *DB) DeleteCredentialsByScopePrefix(prefix string) error {
	_, err := d.sql.Exec(`DELETE FROM credentials WHERE scope LIKE ?`, prefix+"%")
	return err
}
