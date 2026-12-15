package api

import (
	"bytes"
	"strings"
	"testing"
)

func TestBackupCryptoRoundTrip(t *testing.T) {
	plain := []byte("PK\x03\x04 fake zip payload with secrets inside " + strings.Repeat("x", 1000))
	enc, err := encryptBackupBytes("correct horse battery staple", plain)
	if err != nil {
		t.Fatal(err)
	}
	if !isEncryptedBackup(enc) {
		t.Fatal("envelope magic missing")
	}
	if bytes.Contains(enc, []byte("fake zip payload")) {
		t.Fatal("plaintext leaked into ciphertext")
	}
	dec, err := decryptBackupBytes("correct horse battery staple", enc)
	if err != nil {
		t.Fatalf("decrypt with right passphrase: %v", err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatal("round-trip mismatch")
	}
	if _, err := decryptBackupBytes("wrong passphrase", enc); err == nil {
		t.Fatal("wrong passphrase must fail")
	}
	// Tamper detection.
	tampered := append([]byte(nil), enc...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := decryptBackupBytes("correct horse battery staple", tampered); err == nil {
		t.Fatal("tampered ciphertext must fail GCM check")
	}
}

func TestPBKDF2KnownVector(t *testing.T) {
	// RFC 7914 §12 vector: PBKDF2-HMAC-SHA256("password","salt",1,32).
	got := pbkdf2SHA256([]byte("password"), []byte("salt"), 1, 32)
	// Vector verified against Python hashlib.pbkdf2_hmac:
	// 120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b
	want := []byte{
		0x12, 0x0f, 0xb6, 0xcf, 0xfc, 0xf8, 0xb3, 0x2c, 0x43, 0xe7, 0x22, 0x52, 0x56, 0xc4, 0xf8, 0x37,
		0xa8, 0x65, 0x48, 0xc9, 0x2c, 0xcc, 0x35, 0x48, 0x08, 0x05, 0x98, 0x7c, 0xb7, 0x0b, 0xe1, 0x7b,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("PBKDF2 vector mismatch:\n got %x\nwant %x", got, want)
	}
}
