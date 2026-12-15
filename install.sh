#!/bin/sh
# cognos — one-download installer.
# Put this binary on PATH, create the data dir, print the single run command.
# Everything else (models, runtime, corpora) is fetched from INSIDE the app.
set -eu

APP=cognos
DATA_DIR="${COGNOS_HOME:-$HOME/.cognos}"

detect_os() {
  case "$(uname -s)" in
    Linux*)  echo linux ;;
    Darwin*) echo darwin ;;
    *) echo unknown ;;
  esac
}
detect_arch() {
  case "$(uname -m)" in
    aarch64|arm64) echo arm64 ;;
    x86_64|amd64) echo amd64 ;;
    *) echo unknown ;;
  esac
}

OS="$(detect_os)"; ARCH="$(detect_arch)"
echo "cognos installer — $OS/$ARCH"
if [ "$OS" = unknown ] || [ "$ARCH" = unknown ]; then
  echo "unsupported platform: $(uname -s)/$(uname -m)" >&2
  exit 1
fi

# Where to install: Termux layout when detected, else ~/.local/bin.
if [ -n "${PREFIX:-}" ] && [ -d "$PREFIX/bin" ] 2>/dev/null; then
  BIN_DIR="$PREFIX/bin"
else
  BIN_DIR="$HOME/.local/bin"
fi
mkdir -p "$BIN_DIR" "$DATA_DIR"

# Source: $1 path, else ./cognos-bin next to this script, else ./dist artifact.
SRC=""
if [ "${1:-}" != "" ] && [ -f "$1" ]; then SRC="$1"; fi
if [ -z "$SRC" ]; then
  for cand in "./cognos-bin" "./cognos" "./dist/cognos-$OS-$ARCH"; do
    if [ -f "$cand" ]; then SRC="$cand"; break; fi
  done
fi
if [ -z "$SRC" ]; then
  echo "no cognos binary found next to install.sh — run ./build-release.sh first, or pass a path:" >&2
  echo "  ./install.sh /path/to/cognos" >&2
  exit 1
fi

cp "$SRC" "$BIN_DIR/$APP"
chmod +x "$BIN_DIR/$APP"
echo "installed: $BIN_DIR/$APP"
case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "note: $BIN_DIR is not on your PATH — add it, or run: $BIN_DIR/$APP" ;;
esac

cat <<EOF

cognos is installed. That's the whole setup — no package managers, no
model downloads by hand. On first launch the app detects your environment
and offers a one-tap install of the local AI runtime + a phone-sized model:

    $APP            # or: $BIN_DIR/$APP
    open http://127.0.0.1:8080/ and paste the token from the boot log

Data lives in: $DATA_DIR  (override with COGNOS_HOME or -data)
EOF
