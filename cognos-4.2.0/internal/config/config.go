// Package config loads Cronos runtime configuration from flags and env.
// Bindings are loopback-only by default (see EXPANDED_SPEC §0/§8). LAN access
// is opt-in via CRONOS_LAN=1 (legacy COGNOS_LAN=1 is still honoured during
// migration; see migration.go) with pairing codes + device tokens; the
// daemon still refuses wildcard binds without that explicit switch.
package config

import (
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is the immutable runtime configuration resolved at boot.
type Config struct {
	Addr     string // host:port, loopback only
	DataDir  string
	DBPath   string
	Token    string // optional bearer for /api/* (CRONOS_TOKEN, legacy COGNOS_TOKEN honoured)
	LogLevel string
	Vault    string // path of the primary DB (redundant convenience)
}

func defaultDataDir() string {
	if v := os.Getenv("CRONOS_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("COGNOS_HOME"); v != "" {
		return v
	}
	// Existing installs keep their legacy ~/.cognos home in place.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		legacy := filepath.Join(home, ".cognos")
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return "./data"
}

// Resolve parses flags (registered on fs) + environment and validates the result.
func Resolve(args []string) (*Config, error) {
	fs := flag.NewFlagSet("cronos", flag.ContinueOnError)
	addr := fs.String("addr", EnvOrLegacy("CRONOS_ADDR", "COGNOS_ADDR", "127.0.0.1:8080"), "listen address (loopback only)")
	data := fs.String("data", defaultDataDir(), "data directory (cronos.db, logs/, cartridges/)")
	token := fs.String("token", EnvOrLegacy("CRONOS_TOKEN", "COGNOS_TOKEN", ""), "API bearer token (env CRONOS_TOKEN)")
	help := fs.Bool("h", false, "show usage")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if *help {
		fs.Usage()
		return nil, fmt.Errorf("help requested")
	}
	if err := validateBind(*addr); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(*data, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	for _, sub := range []string{"logs", "cartridges", "uploads", "models", "runtime", "corpora"} {
		if err := os.MkdirAll(filepath.Join(*data, sub), 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", sub, err)
		}
	}
	dbPath := DBPathFor(*data)
	c := &Config{
		Addr:     *addr,
		DataDir:  *data,
		DBPath:   dbPath,
		Token:    *token,
		LogLevel: EnvOrLegacy("CRONOS_LOG", "COGNOS_LOG", "info"),
		Vault:    dbPath,
	}
	return c, nil
}

// LANEnabled reports whether CRONOS_LAN=1 (or legacy COGNOS_LAN=1) was set.
func LANEnabled() bool {
	v := EnvOrLegacy("CRONOS_LAN", "COGNOS_LAN", "")
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

func validateBind(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid -addr %q: %w", addr, err)
	}
	if _, err := strconv.Atoi(port); err != nil {
		return fmt.Errorf("invalid port in -addr %q", addr)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		if !LANEnabled() {
			return fmt.Errorf("refusing non-loopback bind %q — set CRONOS_LAN=1 to serve on the LAN (pairing required)", addr)
		}
		return nil // explicit opt-in: pairing codes gate access
	}
	ip := net.ParseIP(host)
	if ip != nil && !ip.IsLoopback() {
		return fmt.Errorf("refusing non-loopback bind %q", addr)
	}
	if ip == nil && !strings.EqualFold(host, "localhost") {
		// Hostnames other than localhost could resolve non-loopback; refuse.
		return fmt.Errorf("refusing non-literal bind host %q (use 127.0.0.1 or localhost)", host)
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// TokenPath is where the API token file lives (0600).
func (c *Config) TokenPath() string { return filepath.Join(c.DataDir, "token") }
