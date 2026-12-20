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

# Castwork's launcher fetches castwork-<os>-<arch> from the same release.
unset PROCESSOR_ARCHITECTURE EXPECTED_DB ORVEX_PLUGIN_DATABASE_URL
export CLAUDE_PLUGIN_ROOT="$tmp/castwork checkout" CLAUDE_PLUGIN_DATA="$tmp/castwork cache" DATABASE_URL=
mkdir -p "$CLAUDE_PLUGIN_ROOT"
cp castwork-plugin/BINARY_VERSION "$CLAUDE_PLUGIN_ROOT/"
printf '#!/bin/sh\necho "$*"\n' > "$tmp/native"
if command -v sha256sum >/dev/null; then sha=$(sha256sum < "$tmp/native"); else sha=$(shasum -a 256 < "$tmp/native"); fi
for os in linux darwin windows; do
 for arch in amd64 arm64; do echo "${sha%% *}  castwork-$os-$arch"; done
done > "$CLAUDE_PLUGIN_ROOT/SHA256SUMS"
: > "$tmp/requests"
launcher=castwork-plugin/scripts/castwork
export SYSTEM=Linux CPU=x86_64
"$launcher" mcp > "$tmp/a" &
pid=$!
"$launcher" mcp > "$tmp/b"
wait "$pid"
test "$(cat "$tmp/a")" = mcp
cmp "$tmp/a" "$tmp/b"
test "$(wc -l < "$tmp/requests")" -eq 1
grep -Fq "/download/orvex-v$(cat castwork-plugin/BINARY_VERSION)/castwork-linux-amd64.gz" "$tmp/requests"
export SYSTEM=Darwin CPU=arm64
test "$("$launcher" mcp)" = mcp
grep -Fq "/castwork-darwin-arm64.gz" "$tmp/requests"
export SYSTEM=Linux CPU=x86_64
echo corrupt >> "$tmp/native"
for bin in "$CLAUDE_PLUGIN_DATA"/bin/*/castwork-linux-amd64; do echo corrupt >> "$bin"; done
if "$launcher" mcp 2>"$tmp/failure"; then exit 1; fi
grep -q 'Castwork: SHA-256 mismatch' "$tmp/failure"
echo 'Installer checks passed'
