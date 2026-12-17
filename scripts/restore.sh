#!/bin/sh
set -eu
file=${1:?provide an archive}
target=${2:?provide a new database name}
case "$target" in *[!a-zA-Z0-9_]*|'') exit 2;; esac
docker compose exec -T db pg_restore --list < "$file" >/dev/null
docker compose exec -T db createdb -U postgres "$target"
docker compose exec -T db pg_restore -U postgres --single-transaction --no-owner -d "$target" < "$file"
