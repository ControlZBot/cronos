// Encrypted backup envelope: AES-256-GCM with a PBKDF2-HMAC-SHA256 derived
// key from the user passphrase. Stdlib-only (no x/crypto dependency needed):
// PBKDF2 is implemented directly on crypto/hmac+sha256.
package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

// backupMagic identifies an encrypted Cronos backup envelope. Legacy
// COGNOSBK1 envelopes remain readable during migration.
const backupMagic = "CRONOSBK1\n"

const legacyBackupMagic = "COGNOSBK1\n"

const (
	pbkdf2Iters = 210_000 // OWASP 2023 guidance for PBKDF2-HMAC-SHA256
	saltLen     = 16
	nonceLen    = 12 // GCM standard
	keyLen      = 32
)

// pbkdf2SHA256 derives keyLen bytes from password+salt (RFC 2898).
func pbkdf2SHA256(password []byte, salt []byte, iter, keyLen int) []byte {
	hLen := sha256.Size
	numBlocks := (keyLen + hLen - 1) / hLen
	var dk []byte
	for block := 1; block <= numBlocks; block++ {
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		var blk [4]byte
		binary.BigEndian.PutUint32(blk[:], uint32(block))
		mac.Write(blk[:])
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			mac = hmac.New(sha256.New, password)
			mac.Write(u)
			u = mac.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

// encryptBackupBytes wraps plaintext (a zip) in the encrypted envelope:
// magic || salt || nonce || ciphertext+tag.
func encryptBackupBytes(passphrase string, plaintext []byte) ([]byte, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	key := pbkdf2SHA256([]byte(passphrase), salt, pbkdf2Iters, keyLen)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, nil)
	out := make([]byte, 0, len(backupMagic)+saltLen+nonceLen+len(ct))
	out = append(out, backupMagic...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

// decryptBackupBytes reverses encryptBackupBytes. Wrong passphrase ⇒ error
// (GCM tag mismatch) — never partial plaintext.
func backupMagicLen(data []byte) int {
	if len(data) >= len(backupMagic) && string(data[:len(backupMagic)]) == backupMagic {
		return len(backupMagic)
	}
	if len(data) >= len(legacyBackupMagic) && string(data[:len(legacyBackupMagic)]) == legacyBackupMagic {
		return len(legacyBackupMagic)
	}
	return 0
}

func decryptBackupBytes(passphrase string, data []byte) ([]byte, error) {
	mlen := backupMagicLen(data)
	if mlen == 0 || len(data) < mlen+saltLen+nonceLen {
		return nil, fmt.Errorf("backup too short / not an encrypted Cronos backup")
	}
	rest := data[mlen:]
	salt := rest[:saltLen]
	nonce := rest[saltLen : saltLen+nonceLen]
	ct := rest[saltLen+nonceLen:]
	key := pbkdf2SHA256([]byte(passphrase), salt, pbkdf2Iters, keyLen)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt failed (wrong passphrase?): %w", err)
	}
	return pt, nil
}

// isEncryptedBackup reports whether data carries our envelope.
func isEncryptedBackup(data []byte) bool {
	return backupMagicLen(data) > 0
}
