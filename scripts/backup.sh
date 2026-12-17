#!/bin/sh
set -eu
umask 077
file=${1:?provide a new archive path}
set -C
docker compose exec -T db pg_dump -U postgres -Fc -d orvex > "$file"
docker compose exec -T db pg_restore --list < "$file" >/dev/null
