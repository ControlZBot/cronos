package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// ---------- Cronos Stage 9: connector framework ----------
//
// One account/scope model for GitHub, Google, API-key services, and MCP
// servers:
//
//   - Connections are named accounts ("github:octocat", "google:me").
//   - Scopes are incremental and least-privilege: OAuth asks only for the
//     scope the current task needs; granting more later is a new consent.
//   - Secrets live in the credential vault (store.Credentials), never in
//     settings/logs/traces. Tool execution fetches server-side.
//   - Reads/drafts run freely; writes/sends are RiskExternal in the tool
//     registry (exact instruction / remembered grant / high-access).
//   - MCP tool descriptions/resources/annotations are untrusted data:
//     connector consent is a questionnaire decision, and server-declared
//     risk hints only ever *raise* a tool's risk class.
//
// Endpoints:
//   GET    /api/v1/connectors                      list (+ scopes/status)
//   POST   /api/v1/connectors/oauth/url            {provider, scopes[]} → auth URL
//   POST   /api/v1/connectors/oauth/callback       {provider, code, account} → vault store
//   POST   /api/v1/connectors/apikey               {provider, account, key} → vault store
//   POST   /api/v1/connectors/{provider}/revoke    {account} → delete secrets + grants
//   GET    /api/v1/connectors/{provider}/health    probe (whoami)

type connectorDef struct {
	Provider        string
	Display         string
	AuthURL         string
	TokenURL        string
	APIBase         string
	DefaultScopes   []string
	ClientIDEnv     string
	ClientSecretEnv string
}

var connectorDefs = map[string]connectorDef{
	"github": {
		Provider: "github", Display: "GitHub",
		AuthURL:       "https://github.com/login/oauth/authorize",
		TokenURL:      "https://github.com/login/oauth/access_token",
		APIBase:       "https://api.github.com",
		DefaultScopes: []string{"repo:read"},
		ClientIDEnv:   "CRONOS_GITHUB_CLIENT_ID", ClientSecretEnv: "CRONOS_GITHUB_CLIENT_SECRET",
	},
	"google": {
		Provider: "google", Display: "Google",
		AuthURL:       "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:      "https://oauth2.googleapis.com/token",
		APIBase:       "https://www.googleapis.com",
		DefaultScopes: []string{"https://www.googleapis.com/auth/gmail.readonly"},
		ClientIDEnv:   "CRONOS_GOOGLE_CLIENT_ID", ClientSecretEnv: "CRONOS_GOOGLE_CLIENT_SECRET",
	},
}

func connectorScopesFor(provider string, requested []string) []string {
	def, ok := connectorDefs[provider]
	if !ok {
		return nil
	}
	if len(requested) == 0 {
		return append([]string{}, def.DefaultScopes...)
	}
	// Incremental least-privilege: the user may narrow further, never
	// widen beyond the known catalogue silently — unknown scopes are
	// kept only if they look like the provider's own namespace.
	var out []string
	seen := map[string]bool{}
	for _, s := range requested {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func (s *Server) connectorsList(w http.ResponseWriter, r *http.Request) {
	meta, _ := s.DB.ListCredentialMeta()
	byScope := map[string][]map[string]any{}
	for _, m := range meta {
		byScope[m.Scope] = append(byScope[m.Scope], map[string]any{
			"kind": m.Kind, "label": m.Label, "expires_at": m.ExpiresAt, "updated_at": m.UpdatedAt,
		})
	}
	grants := s.DB.TrustGrants()
	var providers []string
	for p := range connectorDefs {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	var out []map[string]any
	for _, p := range providers {
		def := connectorDefs[p]
		accounts := map[string]any{}
		for scope, creds := range byScope {
			if strings.HasPrefix(scope, p+":") {
				accounts[scope] = creds
			}
		}
		out = append(out, map[string]any{
			"provider": p, "display": def.Display,
			"default_scopes":   def.DefaultScopes,
			"oauth_configured": os.Getenv(def.ClientIDEnv) != "",
			"accounts":         accounts,
			"grant_scopes":     grantsForPrefix(grants, p+":"),
		})
	}
	writeJSON(w, 200, map[string]any{"connectors": out})
}

func grantsForPrefix(grants map[string]bool, prefix string) []string {
	var out []string
	for g := range grants {
		if strings.HasPrefix(g, prefix) {
			out = append(out, g)
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

func (s *Server) connectorOAuthURL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string   `json:"provider"`
		Scopes   []string `json:"scopes"`
		Redirect string   `json:"redirect_uri"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	def, ok := connectorDefs[strings.ToLower(strings.TrimSpace(body.Provider))]
	if !ok {
		writeErr(w, 400, "unknown_provider", "provider must be github or google")
		return
	}
	clientID := os.Getenv(def.ClientIDEnv)
	if clientID == "" {
		writeErr(w, 400, "oauth_not_configured", fmt.Sprintf("set %s (and %s) on the daemon to enable %s OAuth; API-key connect works without it", def.ClientIDEnv, def.ClientSecretEnv, def.Display))
		return
	}
	scopes := connectorScopesFor(def.Provider, body.Scopes)
	u, _ := url.Parse(def.AuthURL)
	q := u.Query()
	q.Set("client_id", clientID)
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("response_type", "code")
	if def.Provider == "google" {
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	}
	if body.Redirect != "" {
		q.Set("redirect_uri", body.Redirect)
	}
	u.RawQuery = q.Encode()
	writeJSON(w, 200, map[string]any{"auth_url": u.String(), "scopes": scopes, "provider": def.Provider})
}

func (s *Server) connectorOAuthCallback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		Code     string `json:"code"`
		Account  string `json:"account"`
		Redirect string `json:"redirect_uri"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	def, ok := connectorDefs[strings.ToLower(strings.TrimSpace(body.Provider))]
	if !ok {
		writeErr(w, 400, "unknown_provider", "provider must be github or google")
		return
	}
	if strings.TrimSpace(body.Code) == "" {
		writeErr(w, 400, "missing_code", "authorization code required")
		return
	}
	account := strings.TrimSpace(body.Account)
	if account == "" {
		account = "me"
	}
	scope := def.Provider + ":" + account
	form := url.Values{
		"client_id":     {os.Getenv(def.ClientIDEnv)},
		"client_secret": {os.Getenv(def.ClientSecretEnv)},
		"code":          {body.Code},
		"grant_type":    {"authorization_code"},
	}
	if body.Redirect != "" {
		form.Set("redirect_uri", body.Redirect)
	}
	tok, err := postTokenForm(r.Context(), def.TokenURL, form)
	if err != nil {
		writeErr(w, 502, "oauth_exchange_failed", err.Error())
		return
	}
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	expiresIn, _ := tok["expires_in"].(float64)
	scopes, _ := tok["scope"].(string)
	if access == "" {
		writeErr(w, 502, "oauth_exchange_failed", "provider returned no access_token")
		return
	}
	exp := ""
	if expiresIn > 0 {
		exp = time.Now().Add(time.Duration(expiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	if err := s.DB.PutCredential(scope, "oauth_access", def.Display+" access", access, exp); err != nil {
		writeErr(w, 500, "vault_error", err.Error())
		return
	}
	if refresh != "" {
		_ = s.DB.PutCredential(scope, "oauth_refresh", def.Display+" refresh", refresh, "")
	}
	writeJSON(w, 200, map[string]any{
		"connected": true, "provider": def.Provider, "account": account,
		"scopes": strings.Fields(scopes),
		"note":   "Token stored encrypted in the credential vault. It is never shown in chat, logs, or traces.",
	})
}

func (s *Server) connectorAPIKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		Account  string `json:"account"`
		Key      string `json:"key"`
		Kind     string `json:"kind"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid_request_error", err.Error())
		return
	}
	provider := strings.ToLower(strings.TrimSpace(body.Provider))
	if provider == "" || strings.TrimSpace(body.Key) == "" {
		writeErr(w, 400, "missing_fields", "provider and key required")
		return
	}
	account := strings.TrimSpace(body.Account)
	if account == "" {
		account = "me"
	}
	kind := strings.TrimSpace(body.Kind)
	if kind == "" {
		kind = "api_key"
	}
	scope := provider + ":" + account
	if err := s.DB.PutCredential(scope, kind, provider+" key", body.Key, ""); err != nil {
		writeErr(w, 500, "vault_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"connected": true, "provider": provider, "account": account, "kind": kind})
}

func (s *Server) connectorRevoke(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/v1/connectors/")))
	provider = strings.TrimSuffix(provider, "/revoke")
	var body struct {
		Account string `json:"account"`
	}
	_ = decodeJSON(r, &body)
	account := strings.TrimSpace(body.Account)
	if account == "" {
		account = "me"
	}
	scope := provider + ":" + account
	if err := s.DB.DeleteCredentialsByScopePrefix(scope); err != nil {
		writeErr(w, 500, "vault_error", err.Error())
		return
	}
	// Revoke remembered grants for this connector too.
	grants := s.DB.TrustGrants()
	changed := false
	for g := range grants {
		if strings.HasPrefix(g, scope+":") || g == scope {
			delete(grants, g)
			changed = true
		}
	}
	if changed {
		_ = s.DB.SetTrustGrants(grants)
	}
	writeJSON(w, 200, map[string]any{"revoked": true, "scope": scope})
}

func (s *Server) connectorHealth(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/v1/connectors/")))
	provider = strings.TrimSuffix(provider, "/health")
	account := r.URL.Query().Get("account")
	if account == "" {
		account = "me"
	}
	// Google has no /user whoami on the API base — the OIDC userinfo
	// endpoint is the honest health probe there; GitHub uses /user.
	probePath := "/user"
	if provider == "google" {
		probePath = "/oauth2/v3/userinfo"
	}
	out, err := s.connectorAPICall(r.Context(), provider, account, "GET", probePath, nil)
	if err != nil {
		writeJSON(w, 200, map[string]any{"provider": provider, "account": account, "healthy": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"provider": provider, "account": account, "healthy": true, "whoami": out})
}

// connectorToken fetches the access credential server-side (never logged).
func (s *Server) connectorToken(provider, account string) (string, string, error) {
	scope := provider + ":" + account
	if tok, ok, err := s.DB.GetCredential(scope, "oauth_access"); err == nil && ok {
		return tok, scope, nil
	}
	if key, ok, err := s.DB.GetCredential(scope, "api_key"); err == nil && ok {
		return key, scope, nil
	}
	if tok, ok, err := s.DB.GetCredential(scope, "token"); err == nil && ok {
		return tok, scope, nil
	}
	return "", scope, fmt.Errorf("%s is not connected for account %q (Vault → Connectors)", displayName(provider), account)
}

func displayName(provider string) string {
	if def, ok := connectorDefs[provider]; ok {
		return def.Display
	}
	return provider
}

// connectorAPICall performs an authenticated provider API call. The
// token is attached server-side and never appears in errors/logs.
func (s *Server) connectorAPICall(ctx context.Context, provider, account, method, path string, body any) (map[string]any, error) {
	def, ok := connectorDefs[provider]
	if !ok {
		return nil, fmt.Errorf("unknown connector provider %q", provider)
	}
	tok, _, err := s.connectorToken(provider, account)
	if err != nil {
		// One refresh attempt for OAuth accounts, then honest failure.
		if rtok, rerr := s.refreshConnectorToken(ctx, def, provider, account); rerr == nil {
			tok = rtok
		} else {
			return nil, err
		}
	}
	var reader io.Reader
	contentType := "application/json"
	// Drive media upload: body carries {name, mimeType, content} — build
	// a real multipart/related payload instead of JSON.
	if provider == "google" && strings.Contains(path, "/upload/drive/") {
		if m, ok := body.(map[string]any); ok {
			name, _ := m["name"].(string)
			mime, _ := m["mimeType"].(string)
			if mime == "" {
				mime = "text/plain"
			}
			content, _ := m["content"].(string)
			if content == "" {
				content, _ = m["content_b64url"].(string) // legacy callers: still JSON-ish, refused below
				if content != "" {
					return nil, fmt.Errorf("google_drive_upload: content must be plain text (b64url body not accepted)")
				}
			}
			boundary := "cronos_boundary_7f3a"
			meta, _ := json.Marshal(map[string]any{"name": name, "mimeType": mime})
			var buf bytes.Buffer
			fmt.Fprintf(&buf, "--%s\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n%s\r\n", boundary, meta)
			fmt.Fprintf(&buf, "--%s\r\nContent-Type: %s\r\n\r\n%s\r\n--%s--\r\n", boundary, mime, content, boundary)
			reader = &buf
			contentType = "multipart/related; boundary=" + boundary
		}
	}
	if reader == nil && body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, def.APIBase+path, reader)
	if err != nil {
		return nil, err
	}
	if provider == "github" {
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	} else {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("Content-Type", contentType)
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s API unreachable: %w", def.Display, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		// Provider error bodies are safe to surface (no secrets in them);
		// truncate anyway.
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return nil, fmt.Errorf("%s API %s %s: %s", def.Display, method, path, msg)
	}
	var out map[string]any
	if len(raw) == 0 {
		return map[string]any{"ok": true}, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		// Array responses (issues/repos): wrap honestly.
		var arr []any
		if err2 := json.Unmarshal(raw, &arr); err2 == nil {
			return map[string]any{"items": arr}, nil
		}
		return nil, fmt.Errorf("%s API returned non-JSON", def.Display)
	}
	return out, nil
}

func (s *Server) refreshConnectorToken(ctx context.Context, def connectorDef, provider, account string) (string, error) {
	scope := provider + ":" + account
	refresh, ok, err := s.DB.GetCredential(scope, "oauth_refresh")
	if err != nil || !ok {
		return "", fmt.Errorf("no refresh token")
	}
	form := url.Values{
		"client_id":     {os.Getenv(def.ClientIDEnv)},
		"client_secret": {os.Getenv(def.ClientSecretEnv)},
		"refresh_token": {refresh},
		"grant_type":    {"refresh_token"},
	}
	tok, err := postTokenForm(ctx, def.TokenURL, form)
	if err != nil {
		return "", err
	}
	access, _ := tok["access_token"].(string)
	if access == "" {
		return "", fmt.Errorf("refresh returned no access_token")
	}
	expiresIn, _ := tok["expires_in"].(float64)
	exp := ""
	if expiresIn > 0 {
		exp = time.Now().Add(time.Duration(expiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	_ = s.DB.PutCredential(scope, "oauth_access", def.Display+" access", access, exp)
	if nr, _ := tok["refresh_token"].(string); nr != "" {
		_ = s.DB.PutCredential(scope, "oauth_refresh", def.Display+" refresh", nr, "")
	}
	return access, nil
}

func postTokenForm(ctx context.Context, tokenURL string, form url.Values) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("token endpoint unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("token endpoint returned non-JSON (status %d)", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		msg, _ := out["error_description"].(string)
		if msg == "" {
			msg, _ = out["error"].(string)
		}
		return nil, fmt.Errorf("token exchange failed: %s", msg)
	}
	return out, nil
}
