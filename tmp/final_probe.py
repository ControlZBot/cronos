import glob
import json
import os
import shutil
import signal
import subprocess
import sys
import time
import urllib.error
import urllib.request

ROOT = "/workspace"
BIN = ROOT + "/cognos-bin"
DATA = "/tmp/cogfinal"
PORT = 18766
BASE = f"http://127.0.0.1:{PORT}"
LOG = "/tmp/cogfinal.log"
results = []


def check(name, ok, detail=""):
    results.append(bool(ok))
    suffix = f" — {detail}" if detail else ""
    print(("PASS " if ok else "FAIL ") + name + suffix)


def req(path, token=None, method="GET", body=None):
    r = urllib.request.Request(BASE + path, method=method)
    if token:
        r.add_header("Authorization", "Bearer " + token)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        r.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(r, data=data, timeout=10) as resp:
            return resp.status, resp.read().decode(errors="replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace")
    except Exception as e:
        return None, str(e)


# The daemon must refuse any non-loopback bind before serving anything.
bad = subprocess.run(
    [BIN, "-addr", "0.0.0.0:18766", "-data", DATA + "-bad"],
    cwd=ROOT, capture_output=True, text=True, timeout=10,
)
bad_out = (bad.stderr + bad.stdout).strip()
check(
    "refuses 0.0.0.0 bind",
    bad.returncode != 0 and "refusing non-loopback" in bad_out,
    bad_out.splitlines()[-1] if bad_out else "no output",
)

shutil.rmtree(DATA, ignore_errors=True)
os.makedirs(DATA, exist_ok=True)
logf = open(LOG, "w+b")
start = time.monotonic()
proc = subprocess.Popen(
    [BIN, "-addr", f"127.0.0.1:{PORT}", "-data", DATA],
    cwd=ROOT, stdout=logf, stderr=subprocess.STDOUT, start_new_session=True,
)
try:
    tok = ""
    code, body = None, ""
    deadline = start + 15
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            break
        token_path = os.path.join(DATA, "token")
        if os.path.exists(token_path):
            tok = open(token_path).read().strip()
            code, body = req("/api/v1/health", tok)
            if code == 200:
                break
        time.sleep(0.1)
    cold = time.monotonic() - start
    check("cold-start health 200", code == 200, f"{cold:.2f}s status={code} body={body[:120]}")

    rss = "VmRSS unavailable"
    try:
        for line in open(f"/proc/{proc.pid}/status"):
            if line.startswith("VmRSS:"):
                rss = line.strip()
                break
    except Exception as e:
        rss = f"unreadable ({e})"
    check("idle RSS measured", "VmRSS" in rss, rss)

    code, _ = req("/api/v1/health")
    check("token gate returns 401 without token", code == 401, f"status={code}")

    code, body = req("/")
    check("UI shell serves 200 (no redirect)", code == 200 and 'id="app"' in body, f"status={code} len={len(body)}")

    assets = sorted(glob.glob(os.path.join(ROOT, "web/dist/assets/*.js")))
    if assets:
        asset_name = os.path.basename(assets[-1])
        code, body = req("/assets/" + asset_name)
        check("embedded JS asset serves", code == 200 and len(body) > 10000, f"{asset_name} status={code} len={len(body)}")
    else:
        check("embedded JS asset serves", False, "no JS asset found")

    code, body = req("/api/v1/chat", tok, method="POST", body={"message": "cognos listens on port 8080"})
    check(
        "heuristic chat SSE",
        code == 200 and "event: delta" in body and "event: done" in body and '"heuristic":true' in body,
        f"status={code}",
    )

    code, body = req("/api/v1/ingest", tok, method="POST", body={
        "title": "final probe",
        "text": "final probe vault FTS5 RRF checkerboard memory",
    })
    check("ingest paste 201", code == 201, f"status={code} body={body[:160]}")

    code, body = req("/api/v1/search?q=FTS5", tok)
    check("FTS5 search hit", code == 200 and '"bm25_rank":1' in body, f"status={code} body={body[:180]}")

    code, body = req("/api/v1/consolidate", tok, method="POST", body={})
    check("consolidate endpoint", code == 200, f"status={code} body={body[:160]}")

    code, body = req("/api/v1/graph/relations?active=true", tok)
    check("consolidated listens_on_port fact", code == 200 and "listens_on_port" in body and '"8080"' in body, f"status={code} body={body[:180]}")

    code, body = req("/api/v1/device/telemetry", tok)
    check("telemetry responds", code == 200 and "capabilities" in body, f"status={code}")

    # ---- v2 unified-app surface ----
    code, body = req("/api/v1/store/catalog", tok)
    cat_ok = code == 200 and '"runtime"' in body and '"qwen2.5-1.5b-q4"' in body and "huggingface" in body
    check("store catalog (models+runtime+presets)", cat_ok, f"status={code} len={len(body)}")

    code, body = req("/api/v1/onboarding/status", tok)
    ob_ok = code == 200 and '"env"' in body and '"next_steps"' in body
    check("onboarding status", ob_ok, f"status={code} body={body[:160]}")

    code, body = req("/api/v1/store/downloads", tok)
    check("downloads list", code == 200 and '"jobs"' in body, f"status={code}")

    # backup: real zip bytes over the wire
    try:
        r = urllib.request.Request(BASE + "/api/v1/backup", method="GET")
        r.add_header("Authorization", "Bearer " + tok)
        with urllib.request.urlopen(r, timeout=15) as resp:
            blob = resp.read()
        is_zip = blob[:2] == b"PK" and len(blob) > 500
        check("backup zip streams", is_zip, f"len={len(blob)} magic={blob[:2]}")
    except Exception as e:
        check("backup zip streams", False, str(e))

    # doctor subcommand (no daemon needed)
    doc = subprocess.run([BIN, "doctor", "-data", DATA], cwd=ROOT, capture_output=True, text=True, timeout=15)
    doc_ok = doc.returncode == 0 and "cognos doctor" in doc.stdout and "environment" in doc.stdout
    check("cognos doctor CLI", doc_ok, f"rc={doc.returncode} out={doc.stdout[:120]!r}")

    # ---- v3 autonomy surface ----
    code, body = req("/api/v1/automations", tok)
    check("automations list", code == 200, f"status={code}")
    code, body = req("/api/v1/notifications", tok)
    check("notifications inbox", code == 200 and '"unread"' in body, f"status={code}")
    code, body = req("/api/v1/tools", tok)
    check("tools registry (forge+linux)", code == 200 and '"forge_tool"' in body and '"linux_exec"' in body, f"status={code} len={len(body)}")
    code, body = req("/api/v1/mcp/servers", tok)
    check("mcp servers list", code == 200, f"status={code}")
    code, body = req("/api/v1/linux/status", tok)
    check("linux status", code == 200 and '"mode"' in body, f"status={code} body={body[:120]}")
    code, body = req("/api/v1/voice/status", tok)
    check("voice status", code == 200 and '"ready_stt"' in body, f"status={code}")
    code, body = req("/api/v1/update/status", tok)
    check("update status", code == 200 and '"current"' in body, f"status={code} body={body[:120]}")
    code, body = req("/api/v1/agent/runs/list", tok)
    check("persistent runs list", code == 200, f"status={code}")
    code, body = req("/api/v1/audit", tok)
    check("audit log", code == 200, f"status={code}")

    # ---- Tier 2 surface ----
    code, body = req("/api/v1/providers/health", tok)
    check("provider health ledger", code == 200, f"status={code}")
    code, body = req("/api/v1/embeddings/status", tok)
    check("embeddings status + ANN", code == 200 and '"ann"' in body, f"status={code} body={body[:120]}")
    code, body = req("/api/v1/search/debug?q=FTS5", tok)
    check("search debug (ann stats)", code == 200 and '"ann"' in body, f"status={code}")
    code, body = req("/api/v1/privacy/redact-preview", tok, method="POST", body={"text": "key sk-1234567890abcdef done"})
    check("redaction preview", code == 200 and "sk-1234567890abcdef" not in body, f"status={code}")
    code, body = req("/api/v1/knowledge/watches", tok)
    check("watches list", code == 200, f"status={code}")
    code, body = req("/api/v1/attachments", tok)
    check("attachments list", code == 200, f"status={code}")
    # --- v3.1: conversation memory + interop ---
    code, body = req("/api/v1/memory/backfill/status", tok)
    check("v3.1 backfill status", code == 200 and "coverage_pct" in body, f"status={code} body={body[:140]}")
    code, body = req("/api/v1/memory/backfill?limit=100", tok, method="POST", body={})
    check("v3.1 backfill run", code == 200 and "indexed_this_pass" in body, f"status={code}")
    code, body = req("/v1/models", tok)
    check("v3.1 OpenAI /v1/models", code == 200 and "cognos-memory" in body, f"status={code}")
    code, _ = req("/v1/models", "wrong-token")
    check("v3.1 /v1 auth gate", code == 401, f"status={code}")
    code, body = req("/v1/embeddings", tok, method="POST", body={"model": "hash384", "input": "hello memory"})
    check("v3.1 /v1/embeddings", code == 200 and '"embedding"' in body, f"status={code}")
    code, body = req("/.well-known/agent.json")
    check("v3.1 A2A agent card", code == 200 and '"streaming":false' in body.replace(" ", ""), f"status={code}")
    code, body = req("/a2a", tok, method="POST", body={"jsonrpc": "2.0", "id": 1, "method": "tasks/send", "params": {"message": {"parts": [{"type": "text", "text": "probe goal from python"}]}}})
    check("v3.1 A2A tasks/send", code == 200 and '"id"' in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/share/ingest", tok, method="POST", body={"title": "probe share", "text": "the amber weasel stores acorns in a teapot"})
    check("v3.1 share ingest", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:120]}")
    code, body = req("/api/v1/search?q=amber+weasel", tok)
    check("v3.1 shared text searchable", code == 200 and "weasel" in body, f"status={code}")
    code, body = req("/api/v1/bridge/status", tok)
    check("v3.1 bridge honest-off", code == 200 and '"available":false' in body.replace(" ", ""), f"status={code} body={body[:120]}")
    md = "---\nname: probe-skill\ndescription: probe\n---\n\n## Steps\n\n- Step 1: `device_info` {}\n"
    code, body = req("/api/v1/skills/import", tok, method="POST", body={"markdown": md})
    check("v3.1 SKILL.md import", code == 200, f"status={code} body={body[:120]}")
    code, body = req("/api/v1/skills/export/probe-skill", tok)
    check("v3.1 SKILL.md export", code == 200 and "probe-skill" in body, f"status={code}")
    # --- v3.2 Eco Sentinel + tasks + clock ---
    code, body = req("/api/v1/eco", tok)
    check("v3.2 GET /eco", code == 200 and '"hot_tools"' in body and '"state"' in body, f"status={code} body={body[:140]}")
    code, body = req("/api/v1/eco", tok, method="POST", body={"mode": "quiet"})
    check("v3.2 eco quiet → sentinel", code == 200 and '"state":"sentinel"' in body.replace(" ", ""), f"status={code} body={body[:140]}")
    code, body = req("/api/v1/eco", tok, method="POST", body={"mode": "loud"})
    check("v3.2 eco bad mode 400", code == 400, f"status={code}")
    code, body = req("/api/v1/eco", tok, method="POST", body={"mode": "auto"})
    check("v3.2 eco back to auto", code == 200, f"status={code}")
    code, body = req("/api/v1/tasks/parse", tok, method="POST", body={"text": "in 20 minutes ping me to stretch"})
    check("v3.2 task parse reminder", code == 200 and '"kind":"reminder"' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/tasks", tok, method="POST", body={"text": "when I plug in tonight, re-embed everything"})
    check("v3.2 task create charging", code == 200 and '"kind":"charging"' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/tasks", tok, method="POST", body={"text": "do a thing"})
    check("v3.2 task unparseable 400", code == 400, f"status={code}")
    code, body = req("/api/v1/tasks/list", tok)
    check("v3.2 tasks/list", code == 200 and "charging_tasks" in body, f"status={code}")
    # chat trace carries the persistent clock line
    code, body = req("/api/v1/chat", tok, method="POST", body={"message": "what time is it right now, and what am I doing chatting at this hour?"})
    check("v3.2 chat trace has clock", code == 200 and '"clock"' in body and "Now:" in body, f"status={code} clock={'Now:' in body}")
    # sessions episodes endpoint (chat history source)
    code, body = req("/api/v1/sessions/1/episodes", tok)
    check("v3.2 chat history episodes", code == 200 and "[]" in body or "content" in body, f"status={code}")
    # --- v3.3 device signals + notifications ---
    code, body = req("/api/v1/device/events", "", method="POST", body={"screen_on": True, "charging": False, "battery_pct": 66})
    check("v3.3 signals push (loopback, no auth)", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:120]}")
    code, body = req("/api/v1/device/signals", tok)
    check("v3.3 signals read fresh", code == 200 and '"known":true' in body.replace(" ", "") and '"fresh":true' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/device/notifications", "", method="POST", body={"package": "com.whatsapp", "title": "Probe", "text": "hello from probe", "post_time_ms": 1700000000000})
    check("v3.3 notif push stored", code == 200 and '"stored":true' in body.replace(" ", ""), f"status={code} body={body[:120]}")
    code, body = req("/api/v1/device/notifications", "", method="POST", body={"package": "com.bank", "title": "OTP", "text": "9999", "muted": True})
    check("v3.3 notif muted dropped", code == 200 and '"stored":false' in body.replace(" ", ""), f"status={code} body={body[:120]}")
    code, body = req("/api/v1/device/notifications/list", tok)
    check("v3.3 notif list has whatsapp not bank", code == 200 and "com.whatsapp" in body and "com.bank" not in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/eco", tok)
    check("v3.3 eco carries signals block", code == 200 and '"signals"' in body and '"present":true' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    # --- v3.4 readiness + diagnostics ---
    code, body = req("/api/v1/readiness", tok)
    check("v3.4 readiness shape", code == 200 and '"android_bridge"' in body and '"status"' in body, f"status={code} body={body[:160]}")
    code, _ = req("/api/v1/readiness")
    check("v3.4 readiness auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/diagnostics", tok)
    check("v3.4 diagnostics shape", code == 200 and '"audit_actions"' in body and '"providers"' in body, f"status={code} body={body[:160]}")
    check("v3.4 diagnostics redacts secrets", "canary-key-must-not-leak" not in body and "hello from probe" not in body and tok not in body, "canary/token scan")
    code, _ = req("/api/v1/diagnostics")
    check("v3.4 diagnostics auth gate", code == 401, f"status={code}")
    # --- v3.5 Today / trust center / actions / integrations ---
    code, body = req("/api/v1/today", tok)
    check("v3.5 today shape + honest calendar", code == 200 and '"calendar"' in body and '"unavailable"' in body and '"suggestions"' in body, f"status={code} body={body[:180]}")
    code, _ = req("/api/v1/today")
    check("v3.5 today auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/integrations", tok)
    check("v3.5 integrations shape", code == 200 and '"android_bridge"' in body and '"providers"' in body and '"mcp"' in body, f"status={code} body={body[:180]}")
    code, _ = req("/api/v1/integrations")
    check("v3.5 integrations auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/memory/timeline?limit=10", tok)
    check("v3.5 timeline shape", code == 200 and '"items"' in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/memory/capture", tok)
    check("v3.5 capture state", code == 200 and '"paused"' in body, f"status={code} body={body[:120]}")
    # notification action: seed via task (creates inbox entry path is scheduler-side;
    # use device notif pushed earlier: com.whatsapp "hello from probe")
    code, body = req("/api/v1/device/notifications/list", tok)
    dev_id = None
    try:
        dev_id = json.loads(body)["device_notifications"][0]["id"]
    except Exception:
        dev_id = None
    if dev_id:
        code, body = req("/api/v1/notifications/action", tok, method="POST", body={"kind": "device_notification", "id": dev_id, "action": "done"})
        check("v3.5 device notif done action", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:160]}")
        code, body = req("/api/v1/notifications/action", tok, method="POST", body={"kind": "device_notification", "id": dev_id, "action": "mute_app"})
        check("v3.5 device notif mute action", code == 200 and "com.whatsapp" in body, f"status={code} body={body[:160]}")
    else:
        check("v3.5 device notif done action", False, "no device notif to act on")
        check("v3.5 device notif mute action", False, "no device notif to act on")
    code, _ = req("/api/v1/notifications/action", method="POST", body={"kind": "notification", "id": 1, "action": "done"})
    check("v3.5 notif action auth gate", code == 401, f"status={code}")

    # --- v3.6 time awareness / time machine / templates / quiet hours ---
    # screen transitions via loopback device events (on -> off -> on)
    code, body = req("/api/v1/device/events", method="POST", body={"screen_on": True, "charging": False, "battery_pct": 80})
    check("v3.6 device events first push ok", code == 200, f"status={code}")
    code, body = req("/api/v1/device/events", method="POST", body={"screen_on": False, "charging": False, "battery_pct": 79})
    check("v3.6 screen-off transition recorded flag", code == 200 and '"transition":true' in body.replace(" ", ""), f"status={code} body={body[:120]}")
    code, body = req("/api/v1/away", tok)
    check("v3.6 away shape", code == 200 and '"status"' in body and ('"ok"' in body or '"unknown"' in body), f"status={code} body={body[:160]}")
    code, _ = req("/api/v1/away")
    check("v3.6 away auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/today", tok)
    check("v3.6 today away section", code == 200 and '"away"' in body and '"quiet_hours"' in body, f"status={code}")
    code, body = req("/api/v1/memory/activity?days=7", tok)
    check("v3.6 activity shape", code == 200 and '"days":7' in body.replace(" ", "") and '"total"' in body, f"status={code} body={body[:140]}")
    code, body = req("/api/v1/memory/onthisday", tok)
    check("v3.6 onthisday shape", code == 200 and '"items"' in body, f"status={code}")
    code, body = req("/api/v1/memory/asof?t=2026-01-01T00%3A00%3A00Z", tok)
    check("v3.6 asof shape", code == 200 and '"items"' in body and '"count"' in body, f"status={code} body={body[:140]}")
    today_str = time.strftime("%Y-%m-%d")
    code, body = req(f"/api/v1/memory/timeline?kind=fact&day={today_str}", tok)
    check("v3.6 timeline day filter shape", code == 200 and '"window"' in body and today_str in body, f"status={code} body={body[:140]}")
    code, body = req("/api/v1/templates", tok)
    check("v3.6 templates list", code == 200 and "morning_brief" in body and "bedtime_quiet" in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/templates", tok, method="POST", body={"id": "morning_brief"})
    check("v3.6 template create morning", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/templates", tok, method="POST", body={"id": "morning_brief"})
    check("v3.6 template idempotent", code == 200 and '"already":true' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/eco/quiet-hours", tok, method="POST", body={"enabled": True, "start": "21:30", "end": "07:00"})
    check("v3.6 quiet hours set", code == 200 and '"enabled":true' in body.replace(" ", ""), f"status={code} body={body[:140]}")
    code, body = req("/api/v1/eco/quiet-hours", tok)
    check("v3.6 quiet hours get", code == 200 and '"start":"21:30"' in body.replace(" ", ""), f"status={code} body={body[:140]}")
    code, _ = req("/api/v1/memory/activity")
    check("v3.6 activity auth gate", code == 401, f"status={code}")
    code, _ = req("/api/v1/templates")
    check("v3.6 templates auth gate", code == 401, f"status={code}")

    # --- v3.7 signal / nudges / privacy receipts / embeddings detection ---
    code, body = req("/api/v1/notifications/signal", tok)
    check("v3.7 signal payload shape", code == 200 and '"priority_score"' in body and '"priority_band"' in body and '"band_counts"' in body and '"groups"' in body, f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/notifications/signal")
    check("v3.7 signal auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/notifications/signal?band=now", tok)
    check("v3.7 signal band filter", code == 200 and '"band_counts"' in body, f"status={code}")
    code, body = req("/api/v1/today", tok)
    check("v3.7 today signal+nudges sections", code == 200 and '"signal"' in body and '"nudges"' in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/memory/privacy?days=28", tok)
    check("v3.7 privacy receipts shape", code == 200 and '"counts"' in body and '"mutes"' in body and '"by_package"' in body, f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/memory/privacy")
    check("v3.7 privacy auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/memory/preflight?retention_days=30", tok)
    check("v3.7 preflight shape", code == 200 and '"prune"' in body, f"status={code} body={body[:160]}")
    # timed mute via capture endpoint, then confirm in privacy receipts
    code, body = req("/api/v1/memory/capture", tok, method="POST", body={"timed_mute": {"package": "com.probe37", "preset": "1h"}})
    check("v3.7 timed mute set", code == 200 and "com.probe37" in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/memory/privacy?days=7", tok)
    check("v3.7 timed mute in receipts", code == 200 and "com.probe37" in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/memory/capture", tok, method="POST", body={"timed_mute": {"package": "com.probe37", "preset": "indefinite"}})
    check("v3.7 timed mute clear", code == 200, f"status={code}")
    # context brief + nudges endpoints (shapes; seeding covered by Go tests)
    code, body = req("/api/v1/memory/context?q=probe37", tok)
    check("v3.7 context brief shape", code == 200 and '"entity"' in body and '"facts"' in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/memory/nudges", tok)
    check("v3.7 nudges list shape", code == 200 and '"nudges"' in body, f"status={code}")
    code, _ = req("/api/v1/memory/nudges")
    check("v3.7 nudges auth gate", code == 401, f"status={code}")
    # embeddings detection present in status + integrations
    code, body = req("/api/v1/embeddings/status", tok)
    check("v3.7 embeddings detection field", code == 200 and '"detection"' in body and '"status"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/integrations", tok)
    check("v3.7 integrations embeddings item", code == 200 and '"embeddings"' in body, f"status={code} body={body[:160]}")
    # signal feedback reset endpoint exists (no-op reset is safe on probe data)
    code, body = req("/api/v1/notifications/signal/feedback", tok, method="POST", body={"reset": True})
    check("v3.7 signal feedback reset", code == 200 and '"reset":true' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    # --- v3.8 quiet signal: confidence, budget, feedback, stats, digests ---
    code, body = req("/api/v1/memory/nudges/stats", tok)
    check("v3.8 nudge stats shape", code == 200 and '"created"' in body and '"acceptance_rate"' in body and '"suppression_counts"' in body, f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/memory/nudges/stats")
    check("v3.8 nudge stats auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/memory/nudges/controls", tok)
    check("v3.8 nudge controls shape", code == 200 and '"sensitivity"' in body and '"budget_daily_cap"' in body and '"digest_llm_summary"' in body, f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/memory/nudges/controls")
    check("v3.8 nudge controls auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/memory/nudges/reset", tok, method="POST", body={})
    check("v3.8 nudge learning reset", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/memory/nudges/controls", tok, method="POST", body={"sensitivity": "strict"})
    check("v3.8 sensitivity set strict", code == 200 and '"sensitivity":"strict"' in body.replace(" ", ""), f"status={code} body={body[:160]}")
    code, body = req("/api/v1/memory/nudges/controls", tok, method="POST", body={"sensitivity": "balanced"})
    check("v3.8 sensitivity restore balanced", code == 200 and '"sensitivity":"balanced"' in body.replace(" ", ""), f"status={code}")
    code, body = req("/api/v1/today", tok)
    check("v3.8 today nudges payload", code == 200 and '"quiet_held"' in body and '"stats_28d"' in body and '"match_kind"' in body or '"nudges"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/templates", tok)
    check("v3.8 evening wrap template listed", code == 200 and "evening_wrap" in body and "Evening wrap" in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/templates", tok, method="POST", body={"id": "evening_wrap"})
    check("v3.8 evening wrap create", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    code, body = req("/api/v1/templates", tok, method="POST", body={"id": "evening_wrap"})
    check("v3.8 evening wrap idempotent", code == 200 and '"already":true' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    # --- v3.9 measured block ---
    code, body = req("/api/v1/search/debug?q=calibration", tok)
    check("v3.9 searchDebug embedder_mode+trace_avg", code == 200 and '"embedder_mode"' in body and '"trace_avg"' in body, f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/search/debug?q=calibration", "")
    check("v3.9 searchDebug auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/memory/context?q=Ali", tok)
    check("v3.9 context knowledge_updates field", code == 200 and '"knowledge_updates"' in body, f"status={code} body={body[:160]}")
    code, body = req("/api/v1/templates", tok, method="POST", body={"id": "weekly_review"})
    check("v3.9 weekly_review create", code == 200 and '"ok":true' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    code, body = req("/api/v1/templates", tok, method="POST", body={"id": "weekly_review"})
    check("v3.9 weekly_review idempotent", code == 200 and '"already":true' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    code, body = req("/api/v1/notifications/signal", tok)
    check("v3.9 signal band_precision", code == 200 and '"band_precision"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/today", tok)
    check("v3.9 today knowledge_updates", code == 200 and '"knowledge_updates"' in body, f"status={code} body={body[:200]}")
    # --- v4.0 companion block ---
    code, body = req("/api/v1/memory/core-blocks", tok)
    check("v4 core blocks defaults", code == 200 and '"blocks"' in body and 'user_model' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/memory/core-blocks", tok, method="POST", body={"name": "user_model", "text": "probe user prefers concise answers"})
    check("v4 core block set", code == 200 and 'probe user' in body, f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/memory/core-blocks")
    check("v4 core blocks auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/proactive", tok)
    check("v4 proactive shape+default digest", code == 200 and '"level":"digest"' in body.replace(" ", "") and '"journal"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/proactive/evaluate", tok, method="POST", body={})
    check("v4 proactive evaluate", code == 200 and '"decisions"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/hardware", tok)
    check("v4 hardware tiers+profiles", code == 200 and '"profiles"' in body and '"vault_scale"' in body and 'estimate' in body.lower(), f"status={code} body={body[:220]}")
    code, _ = req("/api/v1/hardware")
    check("v4 hardware auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/tools/registry", tok)
    check("v4 tools registry shape", code == 200 and '"custom_tools"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/skills/proposals", tok)
    check("v4 skill proposals shape", code == 200 and '"proposals"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/tools", tok)
    check("v4 tool catalog has kernel tools", code == 200 and 'delegate_task' in body and 'invoke_model' in body and 'council_review' in body and 'file_write' in body, f"status={code} body={body[:220]}")
    code, body = req("/api/v1/linux/sessions", tok, method="POST", body={"action": "list"})
    check("v4 linux sessions list", code == 200 and '"sessions"' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/store/catalog", tok)
    check("v4 catalog model tiers", code == 200 and '"model_tier"' in body and '"est_tok_s_cpu"' in body, f"status={code} body={body[:220]}")
    # --- v4.1 measured/council/QNN block ---
    code, body = req("/api/v1/hardware", tok)
    check("v4.1 hardware measured field", code == 200 and '"measured"' in body and '"npu"' in body and '"status"' in body, f"status={code} body={body[:220]}")
    code, body = req("/api/v1/agent/council-settings", tok)
    check("v4.1 council default off", code == 200 and '"mode":"off"' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    code, body = req("/api/v1/agent/council-settings", tok, method="POST", body={"mode": "on_disagreement"})
    check("v4.1 council toggle on", code == 200 and 'on_disagreement' in body, f"status={code} body={body[:200]}")
    code, body = req("/api/v1/agent/council-settings", tok, method="POST", body={"mode": "off"})
    check("v4.1 council toggle off", code == 200 and '"mode":"off"' in body.replace(" ", ""), f"status={code} body={body[:200]}")
    code, _ = req("/api/v1/agent/council-settings")
    check("v4.1 council auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/store/catalog", tok)
    check("v4.1 QNN catalog honesty", code == 200 and 'runtime-qnn-genie' in body and 'Qualcomm' in body and 'NO redistributable' in body, f"status={code} body={body[:220]}")
    code, body = req("/api/v1/store/downloads", tok, method="POST", body={"item_id": "runtime-qnn-genie"})
    check("v4.1 QNN bare start rejected", code == 400 and 'source_url' in body, f"status={code} body={body[:220]}")
    code, body = req("/api/v1/hardware/qnn-probe", tok, method="POST", body={})
    check("v4.1 qnn probe endpoint", code == 200 and '"probed"' in body and '"npu"' in body, f"status={code} body={body[:220]}")
    code, _ = req("/api/v1/hardware/qnn-probe", method="POST", body={})
    check("v4.1 qnn probe auth gate", code == 401, f"status={code}")

    # --- v4.2 GenieX bridge block ---
    code, body = req("/api/v1/geniex/probe", tok, method="POST", body={})
    check("v4.2 geniex probe honest no-bridge", code == 200 and '"detected":false' in body.replace(" ", "") and '"probed":true' in body.replace(" ", ""), f"status={code} body={body[:220]}")
    code, _ = req("/api/v1/geniex/probe", method="POST", body={})
    check("v4.2 geniex probe auth gate", code == 401, f"status={code}")
    code, body = req("/api/v1/hardware", tok)
    check("v4.2 hardware geniex field", code == 200 and '"geniex"' in body and '18082' in body, f"status={code} body={body[:220]}")
finally:
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=5)
    except Exception:
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except Exception:
            pass
    logf.close()
print(f"\n{sum(results)}/{len(results)} final-probe checks passed")
sys.exit(0 if all(results) else 1)
