import io, os, zipfile

class ConcatReader(io.RawIOBase):
    """Seekable reader over two files, so zipfile finds the EOCD record
    at the end without ever materialising a >1GiB joined file."""
    def __init__(self, paths):
        self.paths = paths
        self.sizes = [os.path.getsize(p) for p in paths]
        self.starts = [0]
        for s in self.sizes[:-1]:
            self.starts.append(self.starts[-1] + s)
        self.total = sum(self.sizes)
        self.pos = 0
        self.idx = 0
        self.f = open(paths[0], 'rb')

    def seekable(self): return True
    def readable(self): return True

    def seek(self, offset, whence=0):
        if whence == 0: target = offset
        elif whence == 1: target = self.pos + offset
        else: target = self.total + offset
        self.pos = target
        i = 0
        while i + 1 < len(self.starts) and self.starts[i + 1] <= target:
            i += 1
        self.f.close()
        self.idx = i
        self.f = open(self.paths[i], 'rb')
        self.f.seek(target - self.starts[i])
        return self.pos

    def tell(self): return self.pos

    def read(self, n=-1):
        if n is None or n < 0:
            n = self.total - self.pos
        out = bytearray()
        while n > 0:
            b = self.f.read(n)
            if b:
                out += b
                n -= len(b)
                self.pos += len(b)
            if self.idx + 1 < len(self.paths) and self.pos < self.total:
                self.idx += 1
                self.f.close()
                self.f = open(self.paths[self.idx], 'rb')
            else:
                break
        return bytes(out)

    def readinto(self, b):
        data = self.read(len(b))
        b[:len(data)] = data
        return len(data)

r = ConcatReader(['uploads/v2.42.0.251225.zip', 'uploads/v2.42.0.251225.zip.part2'])
z = zipfile.ZipFile(r)
names = z.namelist()
print(f"total size: {r.total} bytes, files: {len(names)}")

bad = None
tested = 0
for info in z.infolist():
    if info.file_size == 0:
        continue
    try:
        with z.open(info) as f:
            while f.read(1 << 20):
                pass
        tested += 1
    except Exception as e:
        bad = (info.filename, str(e))
        break
print("stream CRC test:", "OK all" if bad is None else f"BAD {bad}", f"({tested} entries read)")

for pat in ['aarch64-android/libQnnHtp', 'aarch64-android/libGenie',
            'aarch64-android/genie-t2t-run', 'libQnnHtpV79', 'libQnnHtpV81',
            'libQnnHtpV81Stub', 'sdk.yaml']:
    hits = [n for n in names if pat in n][:4]
    print(pat, "->", hits if hits else "(none)")

# sdk.yaml version line
for n in names:
    if n.endswith('sdk.yaml'):
        data = z.read(n).decode('utf-8', 'replace')
        for line in data.splitlines():
            if 'version' in line.lower():
                print("SDK:", n, "->", line.strip())
        break
r.close()
