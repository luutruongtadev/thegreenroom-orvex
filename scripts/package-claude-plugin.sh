#!/bin/sh
# Build one zip per target: a local marketplace with the plugin and its binary.
# Unzip it, then /plugin marketplace add <folder>. No credentials or state.
set -eu
cd "$(dirname "$0")/.."
out=${1:-dist}
os=${GOOS:-$(go env GOOS)}
arch=${GOARCH:-$(go env GOARCH)}
case "$os/$arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;;
  *) echo "Supported targets: linux/darwin/windows, amd64/arm64" >&2; exit 1 ;;
esac
# ORVEX_VERSION (a release tag's version) overrides plugin.json in the zip.
version=${ORVEX_VERSION:-$(sed -n 's/.*"version": *"\([0-9.]*\)".*/\1/p' plugin/.claude-plugin/plugin.json)}
case "$version" in
  ''|*[!0-9.]*) echo "Invalid version: $version" >&2; exit 1 ;;
esac
mkdir -p "$out"
out=$(cd "$out" && pwd)
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
name="orvex-plugin-$os-$arch"
root="$stage/$name"
mkdir -p "$root/plugin"
cp -R .claude-plugin "$root/"
cp LICENSE LICENSE.bpmn-js scripts/package/INSTALL.md "$root/"
cp -R plugin/.claude-plugin plugin/.mcp.json plugin/commands plugin/hooks plugin/skills plugin/scripts \
  plugin/BINARY_VERSION plugin/SHA256SUMS "$root/plugin/"
sed "s/\"version\": *\"[0-9.]*\"/\"version\": \"$version\"/" plugin/.claude-plugin/plugin.json > "$root/plugin/.claude-plugin/plugin.json"
grep -q "\"version\": \"$version\"" "$root/plugin/.claude-plugin/plugin.json"
mkdir "$root/plugin/examples"
cp plugin/examples/*.bpmn plugin/examples/*.yaml "$root/plugin/examples/"
# The launcher runs a bundled binary before it would download one.
if [ "$os" = windows ]; then bin="$root/plugin/scripts/orvex.exe"; else bin="$root/plugin/scripts/orvex-native"; fi
CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -buildvcs=false -ldflags="-s -w -X main.buildVersion=$version" -o "$bin" ./cmd/orvex
if command -v sha256sum >/dev/null; then
  echo "$(sha256sum < "$bin" | cut -d" " -f1)  orvex-$os-$arch"
fi
chmod 755 "$bin" "$root/plugin/scripts/orvex"
archive="$name-$version.zip"
rm -f "$out/$archive"
(cd "$stage" && zip -qrX "$out/$archive" "$name")
(
  cd "$out"
  if command -v sha256sum >/dev/null; then
    sha256sum "$archive" > "$archive.sha256"
  else
    shasum -a 256 "$archive" > "$archive.sha256"
  fi
)
echo "$out/$archive"
