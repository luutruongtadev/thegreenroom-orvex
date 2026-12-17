#!/bin/sh
# For the repository's dedicated local Compose database only.
set -eu
cd "$(dirname "$0")/.."
case "${1:-init}" in
  init|sync-password) ;;
  *) echo "Usage: $0 [init|sync-password]" >&2; exit 2 ;;
esac
if [ "${ORVEX_DB_PASSWORD+x}" = x ]; then
  echo 'Unset ORVEX_DB_PASSWORD first. The shell overrides the saved .env password.' >&2
  exit 1
fi
if [ ! -e .env ]; then
  password=$(openssl rand -hex 24)
  (umask 077; set -C; printf 'ORVEX_DB_PASSWORD=%s\n' "$password" > .env)
  unset password
fi
docker compose config --quiet
if [ "${1:-init}" = init ]; then exit 0; fi

# A mismatched password prevents TCP health checks from succeeding. Use the
# official image's local socket for this explicit, operator-requested rotation.
docker compose up -d db
docker compose exec -T db sh -ec '
  for attempt in $(seq 1 30); do
    if pg_isready -q -U postgres -d orvex; then break; fi
    sleep 1
  done
  printf "%s\n%s\n" "$POSTGRES_PASSWORD" "$POSTGRES_PASSWORD" |
    psql -X -w -v ON_ERROR_STOP=1 -U postgres -d orvex -c "\password postgres"
  PGPASSWORD="$POSTGRES_PASSWORD" psql -X -w -h db -U postgres -d orvex -c "SELECT 1" >/dev/null
'
echo 'Verified PostgreSQL login over TCP.'
