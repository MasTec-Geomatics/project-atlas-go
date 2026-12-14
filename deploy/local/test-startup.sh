#!/usr/bin/env bash
# Verify the socket-only initialization server cannot start TCP clients.
set -euo pipefail
cd "$(dirname "$0")"
work="$(mktemp -d)"
project="atlas-startup-${work##*.}"
project="${project,,}"
echo 'SELECT pg_sleep(6);' >"$work/delay.sql"
cat >"$work/override.yaml" <<YAML
services:
  postgis:
    volumes:
      - $work/delay.sql:/docker-entrypoint-initdb.d/01-delay.sql:ro
YAML
compose=(docker compose -p "$project" -f compose.yaml -f "$work/override.yaml")
cleanup() {
    "${compose[@]}" down --volumes
    rm -f "$work/delay.sql" "$work/override.yaml"
    rmdir "$work"
}
trap cleanup EXIT
"${compose[@]}" up -d --no-build migrate-atlas migrate-reference
"${compose[@]}" wait migrate-atlas migrate-reference
# Expand PostgreSQL fixture settings only inside the disposable container.
# shellcheck disable=SC2016
psql=("${compose[@]}" exec -T postgis sh -ec 'export PGPASSWORD="$POSTGRES_PASSWORD"; exec psql "$@"' -- -X -v ON_ERROR_STOP=1 -h 127.0.0.1 -U atlas_dev)
"${psql[@]}" -d atlas -c 'SELECT 1 FROM atlas_auth.reference_roles LIMIT 0'
"${psql[@]}" -d reference -c 'SELECT 1 FROM atlas_etl.datasets LIMIT 0'
