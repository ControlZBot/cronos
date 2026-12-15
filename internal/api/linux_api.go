// Local Linux endpoints: status, exec, pack install, sessions (v4).
package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) linuxStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	caps := s.Linux.Caps()
	caps["packs"] = s.Linux.InstalledPacks()
	// v4: sessions + proot honesty notes + shared workspace.
	caps["sessions"] = s.Linux.Sessions().List()
	caps["workspace_bound"] = s.Linux.Mode() == "proot"
	caps["notes"] = []string{
		"proot uses a fake /proc — process lists are partial; never trust ps output inside the rootfs.",
		"Data dir is bound at /workspace (proot): agent files and Linux files are the same bytes.",
		"Sessions persist vars+cwd via a state file; they are not interactive PTYs (proot limitation, labelled).",
	}
	writeJSON(w, 200, caps)
}

// POST /api/v1/linux/sessions {action,name,cmd?,timeout_s?}
// actions: start|exec|read|kill|list  (read returns scrollback tail)
func (s *Server) linuxSessionsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		Action   string `json:"action"`
		Name     string `json:"name"`
		Cmd      string `json:"cmd"`
		TimeoutS int    `json:"timeout_s"`
		Tail     int    `json:"tail_bytes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	mgr := s.Linux.Sessions()
	switch body.Action {
	case "list":
		writeJSON(w, 200, map[string]any{"sessions": mgr.List(), "mode": s.Linux.Mode()})
	case "start":
		info, err := mgr.Start(body.Name)
		if err != nil {
			writeErr(w, 400, "session_error", err.Error())
			return
		}
		s.audit("linux_session_start", map[string]any{"name": body.Name})
		writeJSON(w, 200, map[string]any{"ok": true, "session": info})
	case "exec":
		timeout := 60 * time.Second
		if body.TimeoutS > 0 {
			timeout = time.Duration(body.TimeoutS) * time.Second
		}
		out, info, err := mgr.Exec(r.Context(), body.Name, body.Cmd, timeout)
		resp := map[string]any{"ok": err == nil, "output": out, "session": info, "mode": s.Linux.Mode()}
		if err != nil {
			resp["error"] = err.Error()
		}
		writeJSON(w, 200, resp)
	case "read":
		tail := body.Tail
		if tail <= 0 {
			tail = 16 * 1024
		}
		out, err := mgr.Read(body.Name, tail)
		if err != nil {
			writeErr(w, 404, "no_output", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"output": out})
	case "kill":
		if err := mgr.Kill(body.Name); err != nil {
			writeErr(w, 400, "session_error", err.Error())
			return
		}
		s.audit("linux_session_kill", map[string]any{"name": body.Name})
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 400, "bad_action", "action must be start|exec|read|kill|list")
	}
}

// linuxJobHTTP: background long-runners under the supervisor (v4 F2).
// POST /api/v1/linux/jobs {name,cmd} → start (nohup-style, pidfile+log)
// POST /api/v1/linux/jobs/stop {name} | GET list via processes endpoint.
func (s *Server) linuxJobHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/linux/jobs"), "/")
	switch {
	case rest == "" && r.Method == http.MethodPost:
		var body struct {
			Name string `json:"name"`
			Cmd  string `json:"cmd"`
		}
		if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Cmd) == "" || strings.TrimSpace(body.Name) == "" {
			writeErr(w, 400, "bad_request", "name and cmd required")
			return
		}
		if !s.Linux.Installed() {
			writeErr(w, 400, "not_installed", "install Local Linux first (Store → Local Linux)")
			return
		}
		logPath := filepath.Join(s.Cfg.DataDir, "logs", "linux-jobs", body.Name+".log")
		_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
		// nohup inside the rootfs; dies with the daemon (honest label).
		wrapped := fmt.Sprintf("nohup /bin/sh -c %s > %s 2>&1 & echo $!", shellQuoteGo(body.Cmd), shellQuoteGo("/workspace/logs/linux-jobs/"+body.Name+".log"))
		out, err := s.Linux.Exec(r.Context(), wrapped, 15*time.Second)
		if err != nil {
			writeErr(w, 500, "job_start_failed", err.Error()+"\n"+out)
			return
		}
		pid := strings.TrimSpace(out)
		s.audit("linux_job_start", map[string]any{"name": body.Name, "pid": pid, "log": logPath})
		writeJSON(w, 201, map[string]any{"ok": true, "name": body.Name, "pid": pid, "log": logPath, "note": "daemon-scoped: dies with the daemon; proot /proc is fake so ps inside the rootfs is unreliable"})
	case rest == "stop" && r.Method == http.MethodPost:
		var body struct {
			Name string `json:"name"`
			PID  string `json:"pid"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, 400, "bad_json", err.Error())
			return
		}
		target := body.PID
		if target == "" {
			writeErr(w, 400, "bad_request", "pid required (proot pidfiles live inside the rootfs; pass the pid returned at start)")
			return
		}
		out, err := s.Linux.Exec(r.Context(), "kill "+target, 10*time.Second)
		s.audit("linux_job_stop", map[string]any{"name": body.Name, "pid": target})
		writeJSON(w, 200, map[string]any{"ok": err == nil, "output": out})
	default:
		writeErr(w, 404, "not_found", "unknown linux job route")
	}
}

func shellQuoteGo(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (s *Server) linuxExecHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	var body struct {
		Cmd      string `json:"cmd"`
		TimeoutS int    `json:"timeout_s"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, 400, "bad_json", err.Error())
		return
	}
	if strings.TrimSpace(body.Cmd) == "" {
		writeErr(w, 400, "missing_cmd", "cmd required")
		return
	}
	timeout := 60 * time.Second
	if body.TimeoutS > 0 {
		timeout = time.Duration(body.TimeoutS) * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout+5*time.Second)
	defer cancel()
	out, err := s.Linux.Exec(ctx, body.Cmd, timeout)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "output": out, "error": err.Error(), "mode": s.Linux.Mode()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "output": out, "mode": s.Linux.Mode()})
}

func (s *Server) linuxPackHTTP(w http.ResponseWriter, r *http.Request) {
	// /api/v1/linux/packs/{dev|media}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 5 {
		writeErr(w, 404, "not_found", "pack name required")
		return
	}
	pack := parts[4]
	if r.Method != "POST" {
		writeErr(w, 405, "method_not_allowed", r.Method)
		return
	}
	if !s.Linux.Installed() {
		writeErr(w, 400, "not_installed", "install Local Linux first (Store → Local Linux)")
		return
	}
	// Start the download-manager pack job (which triggers apk via OnComplete).
	job, err := s.DL.Start("pack-" + pack)
	if err != nil {
		writeErr(w, 400, "bad_pack", err.Error())
		return
	}
	s.audit("linux_pack_start", map[string]any{"pack": pack, "job": job.ID})
	writeJSON(w, 201, map[string]any{"job_id": job.ID, "pack": pack})
}
