#!/usr/bin/env bash
# Build crush-colab from source.
#
# Usage:
#   ./build.sh                 # build ./bin/crush-colab for this machine
#   ./build.sh --all           # cross-compile linux+macos+windows, amd64+arm64
#   ./build.sh --install       # build, then install to ~/.local/bin
#   ./build.sh --test          # go vet + unit tests
#
# Uses a project-local Go toolchain (./.toolchain or ../.toolchain) when
# present, so the host needs no Go installed; falls back to a system `go`
# otherwise. Every build cache it creates lives under ./.build, so a clone
# stays self-contained.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"

# --- toolchain ---------------------------------------------------------------
if [ -x "$HERE/.toolchain/go/bin/go" ]; then
  GO="$HERE/.toolchain/go/bin/go"
elif [ -x "$ROOT/.toolchain/go/bin/go" ]; then
  GO="$ROOT/.toolchain/go/bin/go"
elif command -v go >/dev/null 2>&1; then
  GO="$(command -v go)"
else
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  arch="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
  echo "error: no Go toolchain found (looked for ./.toolchain, ../.toolchain and \$PATH)" >&2
  echo "hint: curl -fsSL https://go.dev/dl/go1.27.4.${os}-${arch}.tar.gz | tar -C '$HERE/.toolchain' -xz" >&2
  exit 1
fi

# Keep every build artifact inside this checkout (no ~/go, no ~/.cache/go-build).
mkdir -p "$HERE/.build"
export GOPATH="${GOPATH:-$HERE/.build/gopath}"
export GOMODCACHE="${GOMODCACHE:-$HERE/.build/gomodcache}"
export GOCACHE="${GOCACHE:-$HERE/.build/gocache}"

VERSION="${CRUSH_COLAB_VERSION:-$(git -C "$HERE" describe --tags --always --dirty 2>/dev/null || echo dev)}"
LDFLAGS="-s -w -X github.com/charmbracelet/crush/internal/version.Version=$VERSION"

OUT="$HERE/bin"
mkdir -p "$OUT"

build_one() { # os arch outfile
  echo "building $3"
  GOOS="$1" GOARCH="$2" CGO_ENABLED=0 "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$3" "$HERE"
}

# vet reports one warning that is present in pristine upstream crush
# (internal/csync: JSONSchemaAlias passes a lock by value). Drop exactly that
# line so a real warning still fails the run and `--test` still reaches the
# tests.
vet() {
  local out filtered
  out="$("$GO" vet ./... 2>&1 || true)"
  filtered="$(printf '%s\n' "$out" | grep -v 'internal/csync/maps.go:.*JSONSchemaAlias passes lock by value' || true)"
  if [ -n "$filtered" ]; then
    printf '%s\n' "$filtered" >&2
    return 1
  fi
}

case "${1:-}" in
  --all)
    build_one linux  amd64 "$OUT/crush-colab-linux-amd64"
    build_one linux  arm64 "$OUT/crush-colab-linux-arm64"
    build_one darwin amd64 "$OUT/crush-colab-darwin-amd64"
    build_one darwin arm64 "$OUT/crush-colab-darwin-arm64"
    build_one windows amd64 "$OUT/crush-colab-windows-amd64.exe"
    build_one windows arm64 "$OUT/crush-colab-windows-arm64.exe"
    ;;
  --test)
    vet
    "$GO" test ./...
    ;;
  --install)
    build_one "$(uname -s | tr '[:upper:]' '[:lower:]')" "$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')" "$OUT/crush-colab"
    mkdir -p "$HOME/.local/bin"
    # Plain install -m: BSD/macOS install has no -D.
    install -m 755 "$OUT/crush-colab" "$HOME/.local/bin/crush-colab"
    echo "installed -> $HOME/.local/bin/crush-colab"
    ;;
  *)
    build_one "$(uname -s | tr '[:upper:]' '[:lower:]')" "$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')" "$OUT/crush-colab"
    echo "built -> $OUT/crush-colab"
    ;;
esac