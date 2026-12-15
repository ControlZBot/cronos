import json, os, shutil, subprocess, sys, time, urllib.request, urllib.error
BASE = "http://127.0.0.1:18767"
DATA = "/tmp/cogv3"
shutil.rmtree(DATA, ignore_errors=True)
os.makedirs(DATA, exist_ok=True)
p = subprocess.Popen(["./cognos-bin", "-addr", "127.0.0.1:18767", "-data", DATA],
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
def req(path, tok=None, method="GET", body=None):
    r = urllib.request.Request(BASE+path, method=method,
        data=json.dumps(body).encode() if body is not None else None,
        headers={"Authorization": "Bearer "+tok} if tok else {})
    if body is not None: r.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(r, timeout=10) as resp:
            return resp.status, json.loads(resp.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode() or "{}")
try:
    for _ in range(40):
        try: tok = open(DATA+"/token").read().strip(); break
        except Exception: time.sleep(0.25)
    # automation: notify-on-ingest rule
    c, b = req("/api/v1/automations", tok, "POST", {"name":"ingest-note","trigger_kind":"event","trigger_expr":"ingest_done","action":"notify","action_payload":{"title":"Ingested!","body":"vault grew"}})
    print("automation create", c, b)
    c, b = req("/api/v1/ingest", tok, "POST", {"title":"probe doc","text":"cognos v3 autonomy probe fact alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima mike november oscar papa quebec romeo sierra tango uniform victor whiskey xray yankee zulu"})
    print("ingest", c, b)
    time.sleep(1.5)
    c, b = req("/api/v1/notifications", tok)
    print("notifications", c, "unread=", b.get("unread"), "count=", len(b.get("notifications", [])))
    c, b = req("/api/v1/automations", tok)
    print("automations", c, [ (a["name"], a["last_status"]) for a in b ] if isinstance(b, list) else b)
    c, b = req("/api/v1/agent/runs/list", tok)
    print("runs list", c, b)
    c, b = req("/api/v1/tools", tok)
    names = [t["name"] for t in b.get("tools", [])] if isinstance(b, dict) else []
    print("tools", c, "forge_tool" in names, "linux_exec" in names, len(names), "tools")
    c, b = req("/api/v1/audit", tok)
    print("audit", c, len(b) if isinstance(b, list) else b)
    c, b = req("/api/v1/skills", tok)
    print("skills", c, b)
finally:
    p.terminate()
    try: p.wait(timeout=5)
    except Exception: p.kill()
print("SMOKE DONE")
