#!/bin/sh
# Build one zip per target: a local marketplace with one plugin and its
# binary. Unzip it, then /plugin marketplace add <folder>. No credentials
# or state.
#   PLUGIN=orvex (default) or castwork. For castwork, CASTWORK_NODE_DIST
#   names a built castwork-node/dist to bundle, and GOOS=node makes the
#   zip without any native binary.
set -eu
cd "$(dirname "$0")/.."
out=${1:-dist}
plugin=${PLUGIN:-orvex}
os=${GOOS:-$(go env GOOS)}
arch=${GOARCH:-$(go env GOARCH)}
case "$plugin" in
  orvex) src=plugin ;;
  castwork) src=castwork-plugin ;;
  *) echo "PLUGIN is orvex or castwork" >&2; exit 1 ;;
esac
case "$os/$arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;;
  node/*) [ "$plugin" = castwork ] || { echo "Only castwork runs on Node.js" >&2; exit 1; } ;;
  *) echo "Supported targets: linux/darwin/windows, amd64/arm64" >&2; exit 1 ;;
esac
# ORVEX_VERSION (a release tag's version) overrides plugin.json in the zip.
version=${ORVEX_VERSION:-$(cat VERSION)}
case "$version" in
  ''|*[!0-9.]*) echo "Invalid version: $version" >&2; exit 1 ;;
esac
mkdir -p "$out"
out=$(cd "$out" && pwd)
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
if [ "$os" = node ]; then name="$plugin-plugin-node"; else name="$plugin-plugin-$os-$arch"; fi
root="$stage/$name"
dir="$root/$src"
mkdir -p "$root/.claude-plugin" "$dir"
# A marketplace with this plugin only, under the same marketplace name.
sed -n '1,/"plugins"/p' .claude-plugin/marketplace.json > "$root/.claude-plugin/marketplace.json"
printf '    {\n      "name": "%s",\n      "source": "./%s"\n    }\n  ]\n}\n' "$plugin" "$src" >> "$root/.claude-plugin/marketplace.json"
cp LICENSE LICENSE.bpmn-js "$root/"
for f in .claude-plugin .mcp.json commands hooks skills scripts BINARY_VERSION SHA256SUMS NODE_SHA256SUMS; do
  if [ -e "$src/$f" ]; then cp -R "$src/$f" "$dir/"; fi
done
sed "s/\"version\": *\"[0-9.]*\"/\"version\": \"$version\"/" "$src/.claude-plugin/plugin.json" > "$dir/.claude-plugin/plugin.json"
grep -q "\"version\": \"$version\"" "$dir/.claude-plugin/plugin.json"
if [ "$plugin" = orvex ]; then
  cp scripts/package/INSTALL.md "$root/"
  mkdir "$dir/examples"
  cp plugin/examples/*.bpmn plugin/examples/*.yaml "$dir/examples/"
else
  cp scripts/package/CASTWORK-INSTALL.md "$root/INSTALL.md"
  nodedist=${CASTWORK_NODE_DIST:?CASTWORK_NODE_DIST names castwork-node/dist}
  mkdir "$dir/scripts/castwork-node"
  for f in castwork.mjs sandbox.mjs castwork.wasm; do cp "$nodedist/$f" "$dir/scripts/castwork-node/"; done
  if [ "$os" = node ]; then echo node > "$dir/RUNTIME"; fi
fi
# The launcher runs a bundled binary before it would download one.
if [ "$os" != node ]; then
  if [ "$os" = windows ]; then bin="$dir/scripts/orvex.exe"; else bin="$dir/scripts/orvex-native"; fi
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -buildvcs=false -ldflags="-s -w -X main.buildVersion=$version" -o "$bin" ./cmd/orvex
  if command -v sha256sum >/dev/null; then
    echo "$(sha256sum < "$bin" | cut -d" " -f1)  orvex-$os-$arch"
  fi
  chmod 755 "$bin"
fi
chmod 755 "$dir/scripts/orvex"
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
