#!/bin/sh
# cognos — release packaging: frontend + static Go binary → one tarball.
# Output: dist/cognos-<version>-<os>-<arch>.tar.gz containing
#   cognos (static binary), install.sh, README.md
# The ONE download. Everything else is fetched in-app.
set -eu
cd "$(dirname "$0")"

VERSION="${VERSION:-4.2.0}"
OS="${OS:-linux}"
ARCH="${ARCH:-arm64}"
command -v go >/dev/null || { echo "go toolchain missing" >&2; exit 1; }
command -v npm >/dev/null || { echo "npm missing" >&2; exit 1; }

echo "== frontend =="
npm --prefix web run build

echo "== binary for $OS/$ARCH (version $VERSION) =="
# sqlite_fts5: bundled FTS5. -buildvcs=false: mandatory in PRoot (no .git access).
# -X sets the embedded version (drives in-app self-update checks).
# Native (arm64 host): fully-static musl build verified to boot in PRoot.
# Cross (CI amd64→arm64 etc.): CGO_ENABLED=0 pure-Go build; the sqlite driver
# still links its bundled amalgamation via cgo-free fallbacks are NOT used —
# CI sets up a cross C toolchain when needed; locally we try static first,
# then a plain build, and say so honestly.
export GOOS="$OS" GOARCH="$ARCH"
if [ "$ARCH" = "$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')" ]; then
  if go build -buildvcs=false -tags sqlite_fts5 -trimpath \
       -ldflags "-linkmode external -extldflags \"-static\" -s -w -X cognos/internal/version.Version=$VERSION" \
       -o cognos-bin . 2>/tmp/cognos-static-build.log; then
    echo "native static build OK"
  else
    echo "static link failed (see /tmp/cognos-static-build.log) — falling back to dynamic build"
    go build -buildvcs=false -tags sqlite_fts5 -trimpath -ldflags "-s -w -X cognos/internal/version.Version=$VERSION" -o cognos-bin .
  fi
else
  echo "cross-compiling $OS/$ARCH (CGO_ENABLED=${CGO_ENABLED:-0})"
  go build -buildvcs=false -tags sqlite_fts5 -trimpath \
    -ldflags "-s -w -X cognos/internal/version.Version=$VERSION" \
    -o cognos-bin .
fi
unset GOOS GOARCH
ls -lh cognos-bin

PKG="dist/cognos-$VERSION-$OS-$ARCH"
mkdir -p "$PKG"
cp cognos-bin "$PKG/cognos"
cp install.sh "$PKG/install.sh"
cp README.md "$PKG/README.md"
tar -czf "$PKG.tar.gz" -C dist "$(basename "$PKG")"
echo "release: $PKG.tar.gz"
ls -lh "$PKG.tar.gz"

# checksums.txt — consumed by in-app self-update (SHA-256 verification).
(cd dist && sha256sum "cognos-$VERSION-$OS-$ARCH.tar.gz" > checksums.txt)
echo "checksums: dist/checksums.txt"
