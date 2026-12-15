#!/usr/bin/env bash
# Verify the socket-only initialization server cannot start TCP clients.
set -euo pipefail
cd "$(dirname "$0")"
work="$(mktemp -d)"
project="atlas-startup-${work##*.}"
project="${project,,}"
echo 'SELECT pg_sleep(6);' >"$work/delay.sql"
chmod 0644 "$work/delay.sql"
cat >"$work/override.yaml" <<YAML
services:
  postgis:
    volumes:
      - $work/delay.sql:/docker-entrypoint-initdb.d/01-delay.sql:ro
YAML
# Pin disposable targets independently of both Doppler and the editable template.
compose=(
    env -i PATH="$PATH" HOME="$HOME"
    POSTGRES_DB=atlas POSTGRES_USER=atlas_fixture
    POSTGRES_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_GRAFANA_PASSWORD="$(cat /proc/sys/kernel/random/uuid)"
    'ATLAS_DATABASE_URL=postgres://postgis/atlas?sslmode=disable'
    'REFERENCE_DATABASE_URL=postgres://postgis/reference?sslmode=disable'
    docker compose --env-file doppler.env.example -p "$project" -f compose.yaml -f "$work/override.yaml"
)
cleanup() {
    local status=$?
    "${compose[@]}" down --volumes || status=1
    rm -f "$work/delay.sql" "$work/override.yaml"
    rmdir "$work"
    exit "$status"
}
trap cleanup EXIT
"${compose[@]}" up -d --no-build migrate-atlas migrate-reference
# Compose can return only the last service's exit code for a combined wait.
for service in migrate-atlas migrate-reference; do
    "${compose[@]}" wait "$service"
done
# Expand PostgreSQL fixture settings only inside the disposable container.
# shellcheck disable=SC2016
psql=("${compose[@]}" exec -T postgis sh -ec 'export PGPASSWORD="$POSTGRES_PASSWORD"; exec psql -U "$POSTGRES_USER" "$@"' -- -X -v ON_ERROR_STOP=1 -h 127.0.0.1)
"${psql[@]}" -d atlas -c 'SELECT 1 FROM atlas_auth.reference_roles LIMIT 0'
"${psql[@]}" -d reference -c 'SELECT 1 FROM atlas_etl.datasets LIMIT 0'
