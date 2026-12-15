import json, os, shutil, subprocess, time, urllib.request, urllib.error
BASE = "http://127.0.0.1:18768"; DATA = "/tmp/cogmcp"
shutil.rmtree(DATA, ignore_errors=True); os.makedirs(DATA, exist_ok=True)
p = subprocess.Popen(["./cognos-bin", "-addr", "127.0.0.1:18768", "-data", DATA],
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
def req(path, tok=None, method="GET", body=None):
    r = urllib.request.Request(BASE+path, method=method,
        data=json.dumps(body).encode() if body is not None else None,
        headers={"Authorization": "Bearer "+tok} if tok else {})
    if body is not None: r.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(r, timeout=15) as resp:
            return resp.status, json.loads(resp.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode() or "{}")
try:
    for _ in range(40):
        try: tok = open(DATA+"/token").read().strip(); break
        except Exception: time.sleep(0.25)
    c, b = req("/api/v1/mcp/servers", tok, "POST", {"name":"cognos-ref","transport":"stdio","command":"cognos-mcp-ref"})
    print("mcp create", c, b)
    sid = b["id"]
    c, b = req(f"/api/v1/mcp/servers/{sid}/connect", tok, "POST", {})
    print("mcp connect", c, "tools:", [t["name"] for t in b.get("tools", [])] if isinstance(b, dict) else b, b.get("error",""))
    c, b = req("/api/v1/tools", tok)
    mcptools = [t["name"] for t in b.get("tools", []) if t["name"].startswith("mcp_")]
    print("registry mcp tools:", mcptools)
    c, b = req(f"/api/v1/mcp/servers/{sid}/disconnect", tok, "POST", {})
    print("mcp disconnect", c, b)
    c, b = req("/api/v1/mcp/presets", tok)
    print("presets", c, len(b) if isinstance(b, list) else b)
finally:
    p.terminate()
    try: p.wait(timeout=5)
    except Exception: p.kill()
print("MCP PROBE DONE")
