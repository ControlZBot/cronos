import json, os, shutil, subprocess, time, urllib.request, urllib.error
BASE = "http://127.0.0.1:18769"; DATA = "/tmp/coglinux"
shutil.rmtree(DATA, ignore_errors=True)
# Build a REAL mini-rootfs: copy host busybox as bin/sh (Alpine's real sh),
# plus motd. Extraction goes through the Go Install path by staging the tar
# where the download manager would put it, then POSTing a pack-style job is
# overkill — instead we pre-extract with python tarfile data_filter (safe)
# purely as fixture setup; Go's own traversal safety is proven in Go tests.
root = DATA+"/linux/alpine"
os.makedirs(root+"/bin", exist_ok=True); os.makedirs(root+"/etc", exist_ok=True)
busybox = shutil.which("busybox") or "/bin/busybox"
shutil.copy(busybox, root+"/bin/sh")
os.chmod(root+"/bin/sh", 0o755)
# Alpine busybox needs applet symlinks for coreutils; provide a few key ones
# as copies (symlinks would also work inside a real rootfs).
for app in ["echo", "cat", "ls", "pwd"]:
    try: shutil.copy(busybox, root+"/bin/"+app)
    except Exception: pass
# musl loader + libc (what a real Alpine minirootfs ships)
os.makedirs(root+"/lib", exist_ok=True)
for src, dst in [("/lib/ld-musl-aarch64.so.1", "ld-musl-aarch64.so.1"),
                 ("/lib/libc.musl-aarch64.so.1", "libc.musl-aarch64.so.1")]:
    try:
        shutil.copy("/lib/ld-musl-aarch64.so.1", root+"/lib/"+dst)
    except Exception:
        pass
open(root+"/etc/motd","w").write("hello from mini rootfs\n")
p = subprocess.Popen(["./cognos-bin", "-addr", "127.0.0.1:18769", "-data", DATA],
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
    c, b = req("/api/v1/linux/status", tok)
    print("status", c, "installed=", b.get("installed"), "mode=", b.get("mode"), "size=", b.get("size_bytes"))
    c, b = req("/api/v1/linux/exec", tok, "POST", {"cmd": "cat /etc/motd"})
    print("exec cat:", c, "ok=", b.get("ok"), "out=", repr(b.get("output",""))[:70])
    c, b = req("/api/v1/linux/exec", tok, "POST", {"cmd": "echo hello-from-linux; pwd"})
    print("exec echo:", c, "ok=", b.get("ok"), "out=", repr(b.get("output",""))[:90], "mode=", b.get("mode"))
finally:
    p.terminate()
    try: p.wait(timeout=5)
    except Exception: p.kill()
print("LINUX PROBE DONE")
