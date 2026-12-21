#!/usr/bin/env bash
# Every Orvex product carries one version, the version of the release tag
# orvex-vX.Y.Z. VERSION holds it; this script writes it into each product
# or checks that each product carries it.
#   scripts/release/version.sh set 1.3.0
#   scripts/release/version.sh check [1.3.0]   (default: the VERSION file)
set -euo pipefail
cd "$(dirname "$0")/../.."
cmd=${1:-check}
version=${2:-$(cat VERSION)}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Invalid version: $version" >&2; exit 1; }

json_files=(plugin/.claude-plugin/plugin.json castwork-plugin/.claude-plugin/plugin.json castwork-node/package.json sdk/react/package.json)
text_files=(VERSION plugin/BINARY_VERSION castwork-plugin/BINARY_VERSION)
# The Spring Boot modules, and the versions of each other they depend on.
mapfile -t poms < <(find sdk/spring-boot -name pom.xml -not -path '*/target/*' | sort)

set_version() {
  for f in "${text_files[@]}"; do printf '%s\n' "$version" > "$f"; done
  for f in "${json_files[@]}"; do
    sed -i.bak -E "0,/\"version\": *\"[^\"]*\"/s//\"version\": \"$version\"/" "$f" && rm -f "$f.bak"
  done
  # npm keeps the package's own version in its lockfile too.
  sed -i.bak -E "1,12s/(\"version\": *\")[^\"]*\"/\1$version\"/" castwork-node/package-lock.json && rm -f castwork-node/package-lock.json.bak
  for f in "${poms[@]}"; do python3 scripts/release/pomversion.py "$f" "$version"; done
}

check_version() {
  local bad=0
  for f in "${text_files[@]}"; do
    [[ "$(cat "$f")" == "$version" ]] || { echo "$f: $(cat "$f"), want $version" >&2; bad=1; }
  done
  for f in "${json_files[@]}"; do
    got=$(node -p "require('./$f').version")
    [[ "$got" == "$version" ]] || { echo "$f: $got, want $version" >&2; bad=1; }
  done
  for f in "${poms[@]}"; do
    # Every version of an Orvex module, its own and those it depends on.
    while read -r got; do
      [[ "$got" == "$version" ]] || { echo "$f: $got, want $version" >&2; bad=1; }
    done < <(python3 scripts/release/pomversion.py "$f")
  done
  return $bad
}

case $cmd in
  set) set_version; check_version && echo "All products at $version." ;;
  check) check_version && echo "All products at $version." ;;
  *) echo "usage: $0 set|check [X.Y.Z]" >&2; exit 2 ;;
esac
