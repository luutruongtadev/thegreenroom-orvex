#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export CLAUDE_PLUGIN_ROOT="$tmp/checkout dir" CLAUDE_PLUGIN_DATA="$tmp/cache dir" ORVEX_HOME="$tmp/state"
mkdir -p "$CLAUDE_PLUGIN_ROOT" "$tmp/tools"
cp plugin/BINARY_VERSION "$CLAUDE_PLUGIN_ROOT/"
export TEST_DIR=$tmp PATH="$tmp/tools:$PATH" DATABASE_URL=never-pass-app-db
cat > "$tmp/tools/uname" <<'SH'
#!/bin/sh
if [ "$1" = -s ]; then echo "$SYSTEM"; else echo "$CPU"; fi
SH
cat > "$tmp/tools/curl" <<'SH'
#!/bin/sh
set -eu
while [ "$1" != -o ]; do shift; done
echo "$3" >> "$TEST_DIR/requests"
sleep 0.2
gzip -c "$TEST_DIR/native" > "$2"
SH
cat > "$tmp/native" <<'SH'
#!/bin/sh
set -eu
test "${DATABASE_URL:-}" = "${EXPECTED_DB:-}"
test -z "${ORVEX_PLUGIN_DATABASE_URL:-}"
echo "$*"
SH
chmod +x "$tmp/tools/"*
if command -v sha256sum >/dev/null; then sha=$(sha256sum < "$tmp/native"); else sha=$(shasum -a 256 < "$tmp/native"); fi
for os in linux darwin windows; do
 for arch in amd64 arm64; do echo "${sha%% *}  orvex-$os-$arch"; done
done > "$CLAUDE_PLUGIN_ROOT/SHA256SUMS"
launcher=plugin/scripts/orvex
export SYSTEM=Linux CPU=x86_64
test "$("$launcher" dev hook --session)" = '{}'
"$launcher" mcp --dev > "$tmp/a" &
pid=$!
"$launcher" mcp --dev > "$tmp/b"
wait "$pid"
cmp "$tmp/a" "$tmp/b"
test "$(wc -l < "$tmp/requests")" -eq 1
test "$("$launcher" dev hook --session)" = 'dev hook --session'
test "$(wc -l < "$tmp/requests")" -eq 1
export SYSTEM=Darwin CPU=arm64 EXPECTED_DB=dedicated ORVEX_PLUGIN_DATABASE_URL=dedicated
test "$("$launcher" mcp)" = mcp
grep -Fq "/download/orvex-v$(cat plugin/BINARY_VERSION)/orvex-darwin-arm64.gz" "$tmp/requests"
export CPU=x86_64
"$launcher" mcp >/dev/null
export SYSTEM=Linux CPU=aarch64
"$launcher" mcp >/dev/null
test "$(wc -l < "$tmp/requests")" -eq 4
export SYSTEM=MINGW64_NT PROCESSOR_ARCHITECTURE=AMD64
cat > "$tmp/tools/cygpath" <<'SH'
#!/bin/sh
echo "$2"
SH
cat > "$tmp/tools/icacls" <<'SH'
#!/bin/sh
echo "$MSYS2_ARG_CONV_EXCL $*" >> "$TEST_DIR/icacls"
SH
chmod +x "$tmp/tools/cygpath" "$tmp/tools/icacls"
"$launcher" mcp >/dev/null
# Windows: no private modes, and the cache gets its inherited ACL back.
grep -q '^\* .*/bin/[0-9.]* /reset /T /Q$' "$TEST_DIR/icacls"
grep -q '^\* .*/orvex-windows-amd64.exe /reset /T /Q$' "$TEST_DIR/icacls"
for bin in "$CLAUDE_PLUGIN_DATA"/bin/*/orvex-windows-amd64.exe; do
  test "$(stat -c %a "$bin" 2>/dev/null || stat -f %Lp "$bin")" = 755
done
rm -f "$tmp/tools/cygpath" "$tmp/tools/icacls"
export PROCESSOR_ARCHITECTURE=ARM64
"$launcher" mcp >/dev/null
test "$(wc -l < "$tmp/requests")" -eq 6
export SYSTEM=Linux CPU=riscv64
if "$launcher" mcp 2>/dev/null; then exit 1; fi
export CPU=x86_64
echo corrupt >> "$tmp/native"
for bin in "$CLAUDE_PLUGIN_DATA"/bin/*/orvex-linux-amd64; do echo corrupt >> "$bin"; done
if "$launcher" mcp 2>"$tmp/failure"; then exit 1; fi
grep -q 'SHA-256 mismatch' "$tmp/failure"

# Castwork for Node.js: the castwork plugin downloads it, checks each file
# and runs it with node when the native binary cannot run, or when asked.
cast="$tmp/castwork root"
mkdir -p "$cast/scripts" "$tmp/pkg/package/dist"
cp castwork-plugin/scripts/orvex "$cast/scripts/"
cp plugin/BINARY_VERSION "$cast/"
for f in castwork.mjs sandbox.mjs castwork.wasm; do echo "fake $f" > "$tmp/pkg/package/dist/$f"; done
(cd "$tmp/pkg/package/dist" && if command -v sha256sum >/dev/null; then sha256sum castwork.mjs sandbox.mjs castwork.wasm; else shasum -a 256 castwork.mjs sandbox.mjs castwork.wasm; fi) > "$cast/NODE_SHA256SUMS"
(cd "$tmp/pkg" && tar -cf - package | gzip -c > "$tmp/castwork-node.tgz")
# A native binary that policy blocks: it fails to start.
printf '#!/bin/sh\necho "blocked by group policy" >&2\nexit 126\n' > "$tmp/blocked"
if command -v sha256sum >/dev/null; then sha=$(sha256sum < "$tmp/blocked"); else sha=$(shasum -a 256 < "$tmp/blocked"); fi
for os in linux darwin windows; do
 for arch in amd64 arm64; do echo "${sha%% *}  orvex-$os-$arch"; done
done > "$cast/SHA256SUMS"
cat > "$tmp/tools/curl" <<'SH'
#!/bin/sh
set -eu
while [ "$1" != -o ]; do shift; done
echo "$3" >> "$TEST_DIR/requests"
case "$3" in
  */castwork-node-*.tgz) cp "$TEST_DIR/castwork-node.tgz" "$2" ;;
  *) gzip -c "$TEST_DIR/blocked" > "$2" ;;
esac
SH
cat > "$tmp/tools/node" <<'SH'
#!/bin/sh
echo "node $*"
SH
chmod +x "$tmp/tools/curl" "$tmp/tools/node"
export CLAUDE_PLUGIN_ROOT="$cast" SYSTEM=Linux CPU=x86_64 EXPECTED_DB= ORVEX_PLUGIN_DATABASE_URL=
unset PROCESSOR_ARCHITECTURE
version=$(cat plugin/BINARY_VERSION)
out=$("$cast/scripts/orvex" cast mcp 2>"$tmp/err")
test "$out" = "node $CLAUDE_PLUGIN_DATA/bin/$version/castwork-node/castwork.mjs cast mcp"
grep -q 'cannot run on this machine' "$tmp/err"
grep -Fq "/download/orvex-v$version/castwork-node-$version.tgz" "$TEST_DIR/requests"
# Asked for node: no native download. Other commands never use node.
n=$(wc -l < "$TEST_DIR/requests")
test "$(CASTWORK_RUNTIME=node "$cast/scripts/orvex" cast log)" = "node $CLAUDE_PLUGIN_DATA/bin/$version/castwork-node/castwork.mjs cast log"
test "$(wc -l < "$TEST_DIR/requests")" -eq "$n"
if CASTWORK_RUNTIME=native "$cast/scripts/orvex" cast mcp 2>/dev/null; then exit 1; fi
# A changed file is refused, and downloaded again only to be checked.
echo changed >> "$CLAUDE_PLUGIN_DATA/bin/$version/castwork-node/sandbox.mjs"
echo changed >> "$tmp/pkg/package/dist/sandbox.mjs"
(cd "$tmp/pkg" && tar -cf - package | gzip -c > "$tmp/castwork-node.tgz")
if CASTWORK_RUNTIME=node "$cast/scripts/orvex" cast mcp 2>"$tmp/err"; then exit 1; fi
grep -q 'SHA-256 mismatch for Castwork for Node.js' "$tmp/err"
echo 'Installer checks passed'

