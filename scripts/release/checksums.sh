#!/usr/bin/env bash
# The plugins pin what they run by SHA-256: the orvex binary for six
# platforms (plugin/SHA256SUMS, castwork-plugin/SHA256SUMS) and Castwork for
# Node.js (castwork-plugin/NODE_SHA256SUMS). The builds are reproducible, so
# this computes the checksums of the files the release workflow will build
# from this tree. Run it last before tagging, after version.sh set.
#   scripts/release/checksums.sh
# It builds a copy of the files Git tracks, as they are in the working tree:
# ignored files such as a built cmd/orvex/web would be embedded here but are
# absent from the release checkout, and would change the checksums.
set -euo pipefail
cd "$(dirname "$0")/../.."
go_version=$(sed -n 's/^  GO_VERSION: "\(.*\)"$/\1/p' .github/workflows/release.yml)
export GOTOOLCHAIN=go$go_version CGO_ENABLED=0
version=$(cat VERSION)
scripts/release/version.sh check "$version"
out=$(mktemp -d)
trap 'rm -rf -- "$out"' EXIT
mkdir "$out/src"
git ls-files -z --cached | while IFS= read -r -d '' f; do
  if [[ -e $f || -L $f ]]; then printf '%s\0' "$f"; fi
done | tar --null -T - -cf - | tar -xf - -C "$out/src"
for os in darwin linux windows; do
  for arch in amd64 arm64; do
    (cd "$out/src" && GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false -ldflags="-s -w -X main.buildVersion=$version" -o "$out/orvex-$os-$arch" ./cmd/orvex)
  done
done
(cd "$out" && sha256sum orvex-*) > plugin/SHA256SUMS
cp plugin/SHA256SUMS castwork-plugin/SHA256SUMS
(cd "$out/src/castwork-node" && npm ci --no-audit --no-fund --silent && node build.mjs > /dev/null)
(cd "$out/src/castwork-node/dist" && sha256sum castwork.mjs sandbox.mjs castwork.wasm) > castwork-plugin/NODE_SHA256SUMS
echo "Checksums for $version with Go $go_version:"
cat plugin/SHA256SUMS castwork-plugin/NODE_SHA256SUMS
