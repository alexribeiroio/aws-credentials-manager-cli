#!/usr/bin/env sh
set -eu

REPO="${AWSCTX_REPO:-alexribeiroio/aws-credentials-manager-cli}"
VERSION="${AWSCTX_VERSION:-latest}"
AWSCTX_HOME="${AWSCTX_HOME:-"$HOME/.awsctx"}"
BIN_DIR="$AWSCTX_HOME/bin"
DRY_RUN=0

for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=1 ;;
    *) echo "unknown argument: $arg" >&2; exit 2 ;;
  esac
done

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch="amd64" ;;
  aarch64|arm64) arch="arm64" ;;
  *) echo "unsupported architecture: $arch" >&2; exit 1 ;;
esac

case "$os" in
  linux|darwin) ;;
  *) echo "unsupported operating system: $os" >&2; exit 1 ;;
esac

asset="awsctx_${os}_${arch}.tar.gz"
if [ "$VERSION" = "latest" ]; then
  url="https://github.com/${REPO}/releases/latest/download/${asset}"
else
  url="https://github.com/${REPO}/releases/download/${VERSION}/${asset}"
fi

echo "awsctx home: $AWSCTX_HOME"
echo "install dir: $BIN_DIR"
echo "asset: $url"

if [ "$DRY_RUN" = "1" ]; then
  echo "dry-run: no files written"
  exit 0
fi

mkdir -p "$BIN_DIR" "$AWSCTX_HOME/backups/aws" "$AWSCTX_HOME/cache" "$AWSCTX_HOME/logs" "$AWSCTX_HOME/skills/generated" "$AWSCTX_HOME/skills/templates"
chmod 700 "$AWSCTX_HOME" "$BIN_DIR" "$AWSCTX_HOME/backups" "$AWSCTX_HOME/backups/aws" "$AWSCTX_HOME/cache" "$AWSCTX_HOME/logs" "$AWSCTX_HOME/skills" "$AWSCTX_HOME/skills/generated" "$AWSCTX_HOME/skills/templates"

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT INT TERM

if command -v curl >/dev/null 2>&1; then
  curl -fsSL "$url" -o "$tmpdir/$asset"
elif command -v wget >/dev/null 2>&1; then
  wget -q "$url" -O "$tmpdir/$asset"
else
  echo "curl or wget is required" >&2
  exit 1
fi

tar -xzf "$tmpdir/$asset" -C "$tmpdir"
if [ ! -x "$tmpdir/awsctx" ]; then
  echo "release archive did not contain executable awsctx" >&2
  exit 1
fi

install "$tmpdir/awsctx" "$BIN_DIR/awsctx"
"$BIN_DIR/awsctx" --version

case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *)
    echo ""
    echo "Add awsctx to your PATH:"
    echo "  export PATH=\"$BIN_DIR:\$PATH\""
    ;;
esac

