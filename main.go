// cognos — Autonomous Cognitive OS & Agent (single-binary daemon).
// Build: go build -buildvcs=false -trimpath -o cognos .
// Run:   ./cognos -addr 127.0.0.1:8080 -data ./data
package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"cognos/internal/agent"
	"cognos/internal/config"
	"cognos/internal/daemon"
	"cognos/internal/device"
	"cognos/internal/download"
	"cognos/internal/mcp"
	"cognos/internal/memory"
	"cognos/internal/store"
	"cognos/internal/update"
)

//go:embed web/dist
var webFS embed.FS

func main() {
	log.SetFlags(log.LstdFlags)
	// Subcommands that don't start the daemon (zero-config first run).
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "doctor":
			os.Exit(runDoctor(os.Args[2:]))
		case "setup":
			os.Exit(runSetup(os.Args[2:]))
		case "mcp-serve":
			// MCP server mode: expose cognos memory/agent to external MCP
			// hosts over stdio. Boots the real engine (no HTTP listener).
			os.Exit(runMCPServe(os.Args[2:]))
		case "mcp-ref":
			// Bundled reference MCP server (stdio). Data dir from -data flag
			// if present, else ./data (jail root is best-effort).
			dataDir := "./data"
			for i, a := range os.Args {
				if a == "-data" && i+1 < len(os.Args) {
					dataDir = os.Args[i+1]
				}
			}
			os.Exit(mcp.RunRefServer(dataDir))
		}
	}
	// v3 self-update: apply any staged binary swap BEFORE anything else.
	// (Rollback path: a previous boot that died before MarkHealthy restores
	// the .bak binary here and clears the marker.)
	if swapped, note := update.ApplyStaged(); swapped {
		log.Printf("cognos update: %s", note)
		log.Printf("cognos update: restart cognos to run the %s binary", note)
		// If we swapped/rolled back the on-disk binary, the running process
		// is the OLD image; exit so the supervisor/user restarts into the
		// new one. (When no swap was needed this is skipped entirely.)
		os.Exit(42)
	}
	// Boot reached healthy serving on the current binary: clear any
	// pending-health marker (best-effort, after we actually serve below).
	defer update.MarkHealthy()

	cfg, err := config.Resolve(os.Args[1:])
	if err != nil {
		if strings.Contains(err.Error(), "help requested") {
			os.Exit(0)
		}
		log.Fatalf("config: %v", err)
	}

	// Embedded PWA with SPA fallback. Served via http.ServeContent directly
	// (http.FileServer canonical-redirects /index.html → ./, which breaks
	// deep links and iframe previews).
	sub, err := fs.Sub(webFS, "web/dist")
	if err != nil {
		log.Fatalf("embed: %v", err)
	}
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if strings.HasPrefix(p, "api/") {
			http.NotFound(w, r)
			return
		}
		name := p
		if name == "" {
			name = "index.html"
		}
		f, err := sub.Open(name)
		if err != nil {
			// SPA fallback: unknown client routes serve the app shell.
			name = "index.html"
			f, err = sub.Open(name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		// Assets are content-hashed by Vite; index must never cache.
		if name == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		}
		http.ServeContent(w, r, name, st.ModTime(), f.(io.ReadSeeker))
	})

	// One boot path, shared with the Android embedded daemon (internal/daemon):
	// store → server → token file → autostart → automation loops → scheduler
	// → seeded jobs → listen. Errors return here instead of fatal-exiting
	// mid-construction so both hosts report them honestly.
	h, err := daemon.Start(daemon.Options{
		Addr: cfg.Addr, DataDir: cfg.DataDir, Token: cfg.Token, UI: ui,
	})
	if err != nil {
		log.Fatalf("daemon: %v", err)
	}
	// CLI parity with the old boot: the token is printed once at startup.
	// (Embedders must NOT log it — the Android shell reads the token file.)
	log.Printf("cognos token: %s (keep private; header Authorization: Bearer <token>)", h.Token())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer func() { _ = h.Stop(ctx); cancel() }()

	if err := h.Wait(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("serve: %v", err)
	}
}

// seedJobs moved to internal/daemon (shared CLI/Android bootstrap).

// ---------- doctor / setup (zero-config CLI) ----------

// runMCPServe boots the real engine (DB + router + agent) and serves it over
// stdio MCP. Configure hosts with: command=cognos args=["mcp-serve","-data",<dir>].
func runMCPServe(args []string) int {
	cfg, err := config.Resolve(append([]string{"-addr", "127.0.0.1:0"}, args...))
	if err != nil {
		fmt.Fprintf(os.Stderr, "mcp-serve config: %v\n", err)
		return 2
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mcp-serve store: %v\n", err)
		return 2
	}
	defer st.SQL().Close()
	bridge := device.New()
	mem := &memory.Service{DB: st}
	engine := &agent.Engine{DB: st, Tools: &agent.Tools{
		DB: st, DataDir: cfg.DataDir,
		TelemetryFn: func() map[string]any {
			snap := bridge.Snapshot(context.Background(), cfg.DataDir)
			b, _ := json.Marshal(snap)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			return m
		},
		// v3.9: mcp-serve boot has no router here; legacy search path stays
		// hash-backed until a router is wired (nil EmbedderFn = honest fallback).
	}}
	deps := mcp.ServeDeps{
		DB:     st,
		Mem:    mem,
		Device: bridge,
		RunGoal: func(goal string, requireApprove bool) (string, string) {
			run := engine.StartOpts(goal, "mcp-serve", agent.StartOptions{RequireApprove: requireApprove})
			return run.ID, run.Status
		},
	}
	return mcp.RunServe(deps)
}

func parseDataFlag(args []string) string {
	data := "./data"
	for i, a := range args {
		if a == "-data" && i+1 < len(args) {
			data = args[i+1]
		}
		if strings.HasPrefix(a, "-data=") {
			data = strings.TrimPrefix(a, "-data=")
		}
	}
	if v := os.Getenv("COGNOS_HOME"); v != "" {
		data = v
	}
	return data
}

// runDoctor prints an environment/tooling report. Exit 0 always (it's a
// report, not a gate); exit 2 only on hard errors like an unwritable data dir.
func runDoctor(args []string) int {
	dataDir := parseDataFlag(args)
	rep := download.DetectEnv(dataDir)
	fmt.Printf("cognos doctor — environment report\n")
	fmt.Printf("  environment : %s (%s/%s)\n", rep.Kind, rep.OS, rep.Arch)
	fmt.Printf("  data dir    : %s\n", rep.DataDir)
	fmt.Printf("  runtime     : %s\n", yesNo(rep.HasRuntime, rep.RuntimePath))
	fmt.Printf("  models      : %d installed\n", rep.Models)
	fmt.Printf("  free disk   : %s\n", fmtBytes(rep.FreeDiskBytes))
	fmt.Printf("  tools:\n")
	for _, t := range []string{"llama-server", "python3", "apk", "git", "curl", "ollama"} {
		p := rep.Tools[t]
		if p == "" {
			fmt.Printf("    %-14s —\n", t)
		} else {
			fmt.Printf("    %-14s %s\n", t, p)
		}
	}
	// DB-backed counts when present.
	dbPath := dataDir + "/cognos.db"
	if _, err := os.Stat(dbPath); err == nil {
		if st, err := store.Open(dbPath); err == nil {
			stats, _ := st.Stats()
			provs, _ := st.ListProviders()
			fmt.Printf("  vault       : %d episodes, %d chunks, %d providers (%d enabled)\n",
				stats["episodes"], stats["chunks"], len(provs), countEnabled(provs))
			if id, ok := st.GetSetting("local_model_id"); ok && id != "" {
				fmt.Printf("  local model : %s (loaded)\n", strings.Trim(id, "\""))
			} else {
				fmt.Printf("  local model : none loaded (heuristic mode)\n")
			}
			_ = st.SQL().Close()
		}
	} else {
		fmt.Printf("  vault       : not initialized yet (first boot creates it)\n")
	}
	return 0
}

func countEnabled(provs []store.Provider) int {
	n := 0
	for _, p := range provs {
		if p.Enabled {
			n++
		}
	}
	return n
}

func yesNo(ok bool, detail string) string {
	if !ok {
		return "missing"
	}
	if detail != "" {
		return "present (" + detail + ")"
	}
	return "present"
}

func fmtBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	u := -1
	for v >= unit && u < len(units)-1 {
		v /= unit
		u++
	}
	return fmt.Sprintf("%.1f %s", v, units[u])
}

// runSetup installs the runtime + default (or --model) model non-interactively.
// The daemon picks up the results on next boot (autostart loads the model).
func runSetup(args []string) int {
	dataDir := parseDataFlag(args)
	modelID := download.DefaultModelID
	for i, a := range args {
		if a == "--model" && i+1 < len(args) {
			modelID = args[i+1]
		}
		if strings.HasPrefix(a, "--model=") {
			modelID = strings.TrimPrefix(a, "--model=")
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "setup: create data dir: %v\n", err)
		return 2
	}
	rep := download.DetectEnv(dataDir)
	m := download.NewManager(dataDir)
	m.OnProgress = func(p download.Progress) {
		if p.Total > 0 {
			fmt.Printf("\r  %s: %d/%d bytes (%.0f%%)", p.ItemID, p.Bytes, p.Total, float64(p.Bytes)*100/float64(p.Total))
		}
	}
	hadErr := false
	if !rep.HasRuntime {
		fmt.Println("setup: installing llama.cpp runtime…")
		if _, err := m.InstallRuntime(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "\nsetup: runtime install failed: %v\n", err)
			hadErr = true
		} else {
			fmt.Println("\nsetup: runtime installed")
		}
	} else {
		fmt.Println("setup: runtime already present (" + rep.RuntimePath + ")")
	}
	// Download the model via a job so progress + resume work identically.
	fmt.Printf("setup: downloading model %s…\n", modelID)
	j, err := m.Start(modelID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "setup: start model download: %v\n", err)
		return 1
	}
	deadline := time.Now().Add(2 * time.Hour)
	for time.Now().Before(deadline) {
		snap, ok := m.Job(j.ID)
		if !ok {
			break
		}
		switch snap.Status {
		case download.StatusDone:
			fmt.Printf("\nsetup: model ready at %s\n", snap.Path)
			goto after
		case download.StatusError, download.StatusCancelled:
			fmt.Fprintf(os.Stderr, "\nsetup: model download failed: %s (resume with: cognos setup --model %s)\n", snap.Error, modelID)
			return 1
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "setup: timed out waiting for download")
	return 1
after:
	// Record intent so the daemon autostarts this model on boot.
	setupDB(dataDir, modelID)
	fmt.Println("setup: done. Start the daemon with: cognos -data " + dataDir)
	if hadErr {
		return 1
	}
	return 0
}

func setupDB(dataDir, modelID string) {
	dbPath := dataDir + "/cognos.db"
	st, err := store.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "setup: record autostart failed: %v\n", err)
		return
	}
	defer st.SQL().Close()
	// Find the installed file path for the model id.
	m := download.NewManager(dataDir)
	for _, im := range m.InstalledModels() {
		if im.ID == modelID || im.Filename == modelID {
			_ = st.SetSetting("local_model_id", fmt.Sprintf("%q", im.ID))
			_ = st.SetSetting("local_model_path", fmt.Sprintf("%q", im.Path))
			return
		}
	}
	fmt.Fprintf(os.Stderr, "setup: model file not found for autostart record (%s)\n", modelID)
}
