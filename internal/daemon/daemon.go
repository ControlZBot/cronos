// Package daemon is the reusable cognos bootstrap shared by the CLI binary
// (main.go) and the Android embedded build (android/jni, libcognos.so).
//
// Start constructs the store/router/agent/API server exactly as the CLI did,
// listens, and serves in the background. It never calls os.Exit/log.Fatal:
// every failure is returned so embedders (JNI) can report honestly and the
// shell can fall back to external-daemon mode.
package daemon

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cognos/internal/api"
	"cognos/internal/config"
	"cognos/internal/device"
	"cognos/internal/store"
)

// Options configures one daemon instance.
type Options struct {
	Addr    string       // loopback host:port (default 127.0.0.1:8080)
	DataDir string       // cognos.db + token + subdirs (default ./data)
	Token   string       // explicit bearer; empty = persisted token file
	UI      http.Handler // browser UI handler; nil = API-only 404 shell
}

// Handle is a running daemon. Stop shuts it down cleanly; Wait reports the
// serve error (http.ErrServerClosed on graceful stop).
type Handle struct {
	server *api.Server
	http   *http.Server
	store  *store.DB
	token  string
	addr   string

	cancel   context.CancelFunc
	done     chan error
	stopOnce sync.Once
}

// Start boots the daemon and begins serving in the background. The listener
// is bound before Start returns, so a successful return means health probes
// can connect (handlers may still be warming background loops).
func Start(opts Options) (*Handle, error) {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = "./data"
	}
	for _, sub := range []string{"", "logs", "cartridges", "uploads", "models", "runtime", "corpora"} {
		dir := filepath.Join(dataDir, sub)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	cfg := &config.Config{
		Addr:     addr,
		DataDir:  dataDir,
		DBPath:   filepath.Join(dataDir, "cognos.db"),
		Vault:    filepath.Join(dataDir, "cognos.db"),
		Token:    opts.Token,
		LogLevel: "info",
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	bridge := device.New()
	srv, err := api.NewServer(cfg, st, bridge)
	if err != nil {
		_ = st.SQL().Close()
		return nil, fmt.Errorf("server: %w", err)
	}
	// Token: explicit wins; otherwise the persistent 0600 file token. The
	// caller decides whether to surface it (CLI boot log) — embedders must
	// treat it as secret and never log it.
	token := srv.EnsureTokenFile()

	ctx, cancel := context.WithCancel(context.Background())
	h := &Handle{
		server: srv, store: st, token: token, addr: addr,
		cancel: cancel, done: make(chan error, 1),
	}

	// v2: respawn the previously loaded local model, if any. Best-effort.
	go srv.EnsureLocalAutostart()
	// v3: automation tick loop + startup rules.
	srv.StartAutomationLoops()

	// Periodic router thermal/battery refresh (30s tick, cheap reads).
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				snap := bridge.Snapshot(ctx, cfg.DataDir)
				srv.Router.HasThermal = snap.HasThermal
				srv.Router.ThermalMaxC = snap.ThermalMaxC
				srv.Router.HasBattery = snap.BatteryKnown
				srv.Router.BatteryPct = snap.BatteryPct
			}
		}
	}()

	srv.Scheduler.Start()
	seedJobs(st)

	ui := opts.UI
	if ui == nil {
		ui = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		cancel()
		srv.Scheduler.Stop()
		_ = st.SQL().Close()
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	h.http = &http.Server{
		Handler:           srv.Handler(ui),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("cognos listening on http://%s (data=%s)", addr, dataDir)
	go func() { h.done <- h.http.Serve(ln) }()
	return h, nil
}

// Token returns the effective bearer token (secret — never log on embedders).
func (h *Handle) Token() string { return h.token }

// Addr returns the listen address.
func (h *Handle) Addr() string { return h.addr }

// Wait blocks until the HTTP server exits and returns its error.
func (h *Handle) Wait() error { return <-h.done }

// Stop gracefully shuts the daemon down: HTTP drain, scheduler stop, DB close.
// Safe to call more than once; later calls are no-ops.
func (h *Handle) Stop(ctx context.Context) error {
	var err error
	h.stopOnce.Do(func() {
		h.cancel()
		if h.server != nil && h.server.Scheduler != nil {
			h.server.Scheduler.Stop()
		}
		if h.http != nil {
			err = h.http.Shutdown(ctx)
		}
		// Drain the serve goroutine (bounded by the caller's ctx via Shutdown).
		select {
		case <-h.done:
		case <-ctx.Done():
		}
		if h.store != nil {
			_ = h.store.SQL().Close()
		}
	})
	return err
}

// seedJobs inserts the default maintenance jobs on first boot (idempotent).
func seedJobs(st *store.DB) {
	jobs, err := st.ListJobs()
	if err != nil || len(jobs) > 0 {
		return
	}
	now := time.Now()
	defaults := []store.Job{
		{Name: "consolidate", ScheduleKind: "interval", ScheduleExpr: "1m", Action: "consolidate", Enabled: true, NextRunAt: now.Add(time.Minute)},
		{Name: "decay", ScheduleKind: "interval", ScheduleExpr: "1h", Action: "decay_pass", Enabled: true, NextRunAt: now.Add(time.Hour)},
		{Name: "health", ScheduleKind: "interval", ScheduleExpr: "6h", Action: "health_digest", Enabled: true, NextRunAt: now.Add(6 * time.Hour)},
	}
	for _, j := range defaults {
		if _, err := st.CreateJob(j); err != nil {
			log.Printf("seed job %s: %v", j.Name, err)
		}
	}
}
