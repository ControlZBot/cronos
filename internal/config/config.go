// Package config loads cognos runtime configuration from flags and env.
// Bindings are loopback-only by default (see EXPANDED_SPEC §0/§8). LAN access
// is opt-in via COGNOS_LAN=1 (with pairing codes + device tokens); the daemon
// still refuses wildcard binds without that explicit switch.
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
	Token    string // optional bearer for /api/* (COGNOS_TOKEN)
	LogLevel string
	Vault    string // path of the primary DB (redundant convenience)
}

func defaultDataDir() string {
	if v := os.Getenv("COGNOS_HOME"); v != "" {
		return v
	}
	return "./data"
}

// Resolve parses flags (registered on fs) + environment and validates the result.
func Resolve(args []string) (*Config, error) {
	fs := flag.NewFlagSet("cognos", flag.ContinueOnError)
	addr := fs.String("addr", envOr("COGNOS_ADDR", "127.0.0.1:8080"), "listen address (loopback only)")
	data := fs.String("data", defaultDataDir(), "data directory (cognos.db, logs/, cartridges/)")
	token := fs.String("token", os.Getenv("COGNOS_TOKEN"), "API bearer token (env COGNOS_TOKEN)")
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
	c := &Config{
		Addr:     *addr,
		DataDir:  *data,
		DBPath:   filepath.Join(*data, "cognos.db"),
		Token:    *token,
		LogLevel: envOr("COGNOS_LOG", "info"),
		Vault:    filepath.Join(*data, "cognos.db"),
	}
	return c, nil
}

// LANEnabled reports whether COGNOS_LAN=1 was set (opt-in LAN serving).
func LANEnabled() bool {
	v := os.Getenv("COGNOS_LAN")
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
			return fmt.Errorf("refusing non-loopback bind %q — set COGNOS_LAN=1 to serve on the LAN (pairing required)", addr)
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
