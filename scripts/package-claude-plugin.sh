#!/bin/sh
# Build a self-contained local marketplace. No credentials or project state.
set -eu
cd "$(dirname "$0")/.."
out=${1:-dist}
os=${GOOS:-$(go env GOOS)}
arch=${GOARCH:-$(go env GOARCH)}
case "$os/$arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64) ;;
  *) echo "Supported targets: linux/darwin, amd64/arm64" >&2; exit 1 ;;
esac
mkdir -p "$out"
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
name="orvex-claude-$os-$arch"
root="$stage/$name"
mkdir -p "$root/docs" "$root/plugin"
cp -R .claude-plugin LICENSE LICENSE.bpmn-js "$root/"
cp docs/claude-plugin.md "$root/docs/"
cp -R plugin/.claude-plugin plugin/.mcp.json plugin/commands plugin/hooks plugin/skills plugin/scripts plugin/examples "$root/plugin/"
CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=false -ldflags="-s -w" -o "$root/plugin/scripts/orvex-native" ./cmd/orvex
tar -C "$stage" -czf "$out/$name.tar.gz" "$name"
(
  cd "$out"
  if command -v sha256sum >/dev/null; then
    sha256sum "$name.tar.gz" > "$name.tar.gz.sha256"
  else
    shasum -a 256 "$name.tar.gz" > "$name.tar.gz.sha256"
  fi
)
echo "$out/$name.tar.gz"
