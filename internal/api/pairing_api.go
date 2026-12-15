// LAN pairing: 6-digit single-use codes (10 min TTL) minted by the owner,
// exchanged by a second device for a revocable device token. Tokens are
// stored SHA-256-hashed; the raw token is shown exactly once.
package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	pairCodeSetting = "pair_code"
	pairCodeTTL     = 10 * time.Minute
	deviceTokensKey = "device_tokens"
)

type deviceToken struct {
	Hash      string `json:"h"`
	Label     string `json:"label"`
	CreatedAt string `json:"created_at"`
	LastSeen  string `json:"last_seen,omitempty"`
}

func tokenHash(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "cog_" + hex.EncodeToString(b), nil
}

func (s *Server) loadDeviceTokens() []deviceToken {
	var out []deviceToken
	if v, ok := s.DB.GetSetting(deviceTokensKey); ok {
		_ = json.Unmarshal([]byte(strings.Trim(v, `" `)), &out)
	}
	return out
}

func (s *Server) saveDeviceTokens(list []deviceToken) {
	b, _ := json.Marshal(list)
	_ = s.DB.SetSetting(deviceTokensKey, string(b))
}

// deviceTokenValid checks a bearer token against stored hashes.
func (s *Server) deviceTokenValid(tok string) bool {
	if tok == "" {
		return false
	}
	h := tokenHash(tok)
	for _, dt := range s.loadDeviceTokens() {
		if subtle.ConstantTimeCompare([]byte(dt.Hash), []byte(h)) == 1 {
			return true
		}
	}
	return false
}

// POST /api/v1/pairing/code (owner-authenticated) → {code, expires_at}
func (s *Server) pairingCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		writeErr(w, 500, "rand_error", err.Error())
		return
	}
	code := fmt.Sprintf("%06d", uint32(b[0])<<24|uint32(b[1])<<16|uint32(b[2])<<8|uint32(b[3])%1000000)
	if len(code) > 6 {
		code = code[:6]
	}
	exp := time.Now().Add(pairCodeTTL).UTC().Format(time.RFC3339)
	_ = s.DB.SetSetting(pairCodeSetting, code+"|"+exp)
	s.audit("pairing_code_minted", map[string]any{"expires_at": exp})
	writeJSON(w, 201, map[string]any{"code": code, "expires_at": exp, "ttl_sec": int(pairCodeTTL.Seconds())})
}

// POST /api/v1/pairing/redeem {code, label} → {token} (single-use)
// This endpoint is NOT behind withAuth — the code IS the credential. It is
// only reachable when the daemon is LAN-bound or loopback-local; codes are
// 6 digits with a 10-minute window and single-use consumption.
func (s *Server) pairingRedeem(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	v, ok := s.DB.GetSetting(pairCodeSetting)
	ok = ok && v != ""
	if !ok {
		writeErr(w, 400, "no_code", "no pairing code is active — mint one from the owner device")
		return
	}
	parts := strings.SplitN(strings.Trim(v, `"`), "|", 2)
	if len(parts) != 2 {
		writeErr(w, 400, "no_code", "pairing code malformed")
		return
	}
	exp, err := time.Parse(time.RFC3339, parts[1])
	if err != nil || time.Now().After(exp) {
		_ = s.DB.SetSetting(pairCodeSetting, "")
		writeErr(w, 400, "code_expired", "pairing code expired — mint a new one")
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Code), []byte(parts[0])) != 1 {
		writeErr(w, 401, "bad_code", "code does not match")
		return
	}
	// Single-use: consume before issuing.
	_ = s.DB.SetSetting(pairCodeSetting, "")
	tok, err := randomToken()
	if err != nil {
		writeErr(w, 500, "rand_error", err.Error())
		return
	}
	label := body.Label
	if label == "" {
		label = "device " + time.Now().Format("15:04")
	}
	list := s.loadDeviceTokens()
	list = append(list, deviceToken{
		Hash: tokenHash(tok), Label: label,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	s.saveDeviceTokens(list)
	s.audit("device_paired", map[string]any{"label": label})
	writeJSON(w, 201, map[string]any{"token": tok, "label": label})
}

// GET /api/v1/pairing/devices (owner) → labels only (never hashes/tokens)
func (s *Server) pairingDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	out := []map[string]any{}
	for i, dt := range s.loadDeviceTokens() {
		out = append(out, map[string]any{
			"index": i, "label": dt.Label, "created_at": dt.CreatedAt, "last_seen": dt.LastSeen,
		})
	}
	writeJSON(w, 200, out)
}

// DELETE /api/v1/pairing/devices?index=N (owner revokes)
func (s *Server) pairingRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != "DELETE" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	idx, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err != nil {
		writeErr(w, 400, "bad_index", "index required")
		return
	}
	list := s.loadDeviceTokens()
	if idx < 0 || idx >= len(list) {
		writeErr(w, 404, "not_found", "no such device")
		return
	}
	label := list[idx].Label
	list = append(list[:idx], list[idx+1:]...)
	s.saveDeviceTokens(list)
	s.audit("device_revoked", map[string]any{"label": label})
	writeJSON(w, 200, map[string]any{"revoked": label})
}
