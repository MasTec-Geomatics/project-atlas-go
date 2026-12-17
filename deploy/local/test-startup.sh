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
    ATLAS_API_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_IAM_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_IAM_AUTHORITY_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_ETL_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_IAM_WORKER_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_IAM_WORKER_AUTHORITY_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_EXECUTOR_PASSWORD="$(cat /proc/sys/kernel/random/uuid):@/"
    ATLAS_GRAFANA_PASSWORD="$(cat /proc/sys/kernel/random/uuid)"
    'ATLAS_DATABASE_URL=postgres://postgis/atlas?sslmode=verify-full&sslrootcert=/db/ca.crt'
    'REFERENCE_DATABASE_URL=postgres://postgis/reference?sslmode=verify-full&sslrootcert=/db/ca.crt'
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
"${compose[@]}" up -d --no-build api-grants
# Compose can return only the last service's exit code for a combined wait.
for service in tls migrate-atlas migrate-reference api-grants; do
    "${compose[@]}" wait "$service"
done
# Keep the disposable owner and restricted passwords inside the grant container.
"${compose[@]}" run --rm -T --no-deps --entrypoint bash api-grants -s <test-grants.sh
