#!/usr/bin/env bash
# The files of release orvex-vX.Y.Z, one line each: every product, every
# release, whether or not it changed. The release workflow publishes only
# when it has built exactly these files.
#   scripts/release/assets.sh 1.3.0
set -euo pipefail
v=${1:?version}
targets="linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64"
for t in $targets; do echo "orvex-$t.gz"; done
echo SHA256SUMS
for t in $targets; do echo "orvex-plugin-$t-$v.zip"; done
for t in $targets; do echo "castwork-plugin-$t-$v.zip"; done
echo "castwork-plugin-node-$v.zip"
echo "castwork-node-$v.tgz"
echo "orvex-engine-linux-amd64-$v.tar.gz"
echo "orvex-engine-linux-arm64-$v.tar.gz"
echo "orvex-spring-boot-starter-$v.zip"
echo "orvex-react-$v.tgz"
echo "orvex-sdk-$v.zip"
echo RELEASE-SHA256SUMS
