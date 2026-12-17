#!/bin/sh
# Isolated Compose project. Only publish ports on loopback.
set -eu
cd "$(dirname "$0")/.."
umask 077
mkdir -p .playground
if [ ! -s .playground/password ]; then
  openssl rand -hex 24 > .playground/password
fi
export ORVEX_DB_PASSWORD="$(cat .playground/password)"
export ORVEX_DEV=1 ORVEX_CAPTURE_OUTPUT=1
export ORVEX_ISSUER='' ORVEX_AUDIENCE='' ORVEX_POLICIES='' ORVEX_PLATFORM_ADMINS=''
compose() { docker compose -p orvex-playground -f compose.yaml "$@"; }
case "${1:-up}" in
  stop) compose down; exit ;;
  logs) compose logs --tail 100; exit ;;
  start) compose up -d --no-build ;;
  up)
    if [ -n "${ORVEX_BUILD_CA:-}" ]; then
      docker build --secret "id=ca,src=$ORVEX_BUILD_CA" -t orvex-playground-engine .
      compose up -d --no-build
    else
      compose up -d --build
    fi
    ;;
  *) echo 'Usage: scripts/playground.sh [up|start|logs|stop]' >&2; exit 2 ;;
esac
for i in $(seq 1 60); do
  if curl -fsS --max-time 2 http://127.0.0.1:8788/readyz >/dev/null 2>&1; then
    echo 'Local demo ready at http://127.0.0.1:8788/?tenant=demo'
    echo 'Inbox /inbox · Modeler /modeler · Verify /verify · Releases /deployments'
    exit 0
  fi
  sleep 1
done
compose logs --tail 20 engine
exit 1
