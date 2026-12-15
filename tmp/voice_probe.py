import json, os, shutil, subprocess, time, urllib.request, urllib.error, uuid
BASE = "http://127.0.0.1:18770"; DATA = "/tmp/cogvoice"
shutil.rmtree(DATA, ignore_errors=True); os.makedirs(DATA, exist_ok=True)
p = subprocess.Popen(["./cognos-bin", "-addr", "127.0.0.1:18770", "-data", DATA],
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
def req(path, tok=None, method="GET", body=None, raw=None, ctype=None):
    data = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
    r = urllib.request.Request(BASE+path, method=method, data=data,
        headers={"Authorization": "Bearer "+tok} if tok else {})
    if body is not None: r.add_header("Content-Type", "application/json")
    if ctype: r.add_header("Content-Type", ctype)
    try:
        with urllib.request.urlopen(r, timeout=15) as resp:
            b = resp.read()
            try: return resp.status, json.loads(b.decode() or "{}")
            except Exception: return resp.status, {"raw": b[:60].decode("utf-8","replace")}
    except urllib.error.HTTPError as e:
        b = e.read()
        try: return e.code, json.loads(b.decode() or "{}")
        except Exception: return e.code, {"raw": b[:60].decode("utf-8","replace")}
try:
    for _ in range(40):
        try: tok = open(DATA+"/token").read().strip(); break
        except Exception: time.sleep(0.25)
    c, b = req("/api/v1/voice/status", tok)
    print("status", c, b)
    c, b = req("/api/v1/voice/synthesize", tok, "POST", {"text": "hello cognos"})
    print("synthesize (not installed):", c, b)
    # multipart transcribe with fake audio bytes
    boundary = "----cog" + uuid.uuid4().hex
    payload = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"audio\"; filename=\"x.webm\"\r\nContent-Type: audio/webm\r\n\r\n".encode()
               + b"FAKEAUDIOBYTES" + f"\r\n--{boundary}--\r\n".encode())
    c, b = req("/api/v1/voice/transcribe", tok, "POST", raw=payload, ctype=f"multipart/form-data; boundary={boundary}")
    print("transcribe (not installed):", c, b)
finally:
    p.terminate()
    try: p.wait(timeout=5)
    except Exception: p.kill()
print("VOICE PROBE DONE")
