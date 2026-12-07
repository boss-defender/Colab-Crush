#!/usr/bin/env bash
# Install crush-colab without root.
#
#   ./install.sh              build from this checkout, install to ~/.local/bin
#   ./install.sh --prefix DIR install to DIR/bin instead
#   ./install.sh --binary     install ./bin/crush-colab if it already exists
#
# Works on any Linux distribution and on macOS: it only needs a shell, and a Go
# toolchain when it has to build (the project-local one counts).
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PREFIX="${PREFIX:-$HOME/.local}"
FROM_BINARY=0

while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) PREFIX="${2:?--prefix needs a directory}"; shift 2 ;;
    --binary) FROM_BINARY=1; shift ;;
    -h|--help) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

BIN="$PREFIX/bin"
mkdir -p "$BIN"

if [ "$FROM_BINARY" = 1 ]; then
  SRC="$HERE/bin/crush-colab"
  if [ ! -x "$SRC" ]; then
    echo "error: $SRC does not exist; run ./build.sh first" >&2
    exit 1
  fi
else
  "$HERE/build.sh" >/dev/null
  SRC="$HERE/bin/crush-colab"
fi
install -m 755 "$SRC" "$BIN/crush-colab"

echo "installed: $BIN/crush-colab"
case ":$PATH:" in
  *":$BIN:"*) ;;
  *)
    echo
    echo "$BIN is not on your PATH. Add it, for example:"
    echo "  echo 'export PATH=\"$BIN:\$PATH\"' >> ~/.profile"
    ;;
esac
echo
echo "next:"
echo "  1. start your Colab notebook and copy the trycloudflare URL"
echo "  2. crush-colab model add https://...trycloudflare.com"
echo "  3. crush-colab"