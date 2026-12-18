#!/bin/sh
# Build a self-contained local marketplace. No credentials or project state.
set -eu
cd "$(dirname "$0")/.."
out=${1:-dist}
os=${GOOS:-$(go env GOOS)}
arch=${GOARCH:-$(go env GOARCH)}
case "$os/$arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;;
  *) echo "Supported targets: linux/darwin/windows, amd64/arm64" >&2; exit 1 ;;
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
if [ "$os" = windows ]; then
  # Hooks and the MCP server call scripts/orvex. Windows finds orvex.exe
  # for that name, in Git Bash, cmd.exe and Claude Code alike; the POSIX
  # launcher would shadow it in Git Bash.
  rm "$root/plugin/scripts/orvex"
  printf '%s\n' '{"orvex":{"command":"${CLAUDE_PLUGIN_ROOT}/scripts/orvex.exe","args":["mcp","--dev","--claude"]}}' > "$root/plugin/.mcp.json"
  bin="$root/plugin/scripts/orvex.exe"
  archive="$name.zip"
else
  bin="$root/plugin/scripts/orvex-native"
  archive="$name.tar.gz"
fi
CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=false -ldflags="-s -w" -o "$bin" ./cmd/orvex
out=$(cd "$out" && pwd)
if [ "$os" = windows ]; then
  rm -f "$out/$archive"
  (cd "$stage" && zip -qr "$out/$archive" "$name")
else
  tar -C "$stage" -czf "$out/$archive" "$name"
fi
(
  cd "$out"
  if command -v sha256sum >/dev/null; then
    sha256sum "$archive" > "$archive.sha256"
  else
    shasum -a 256 "$archive" > "$archive.sha256"
  fi
)
echo "$out/$archive"
