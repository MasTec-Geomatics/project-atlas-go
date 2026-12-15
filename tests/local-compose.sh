#!/usr/bin/env bash
# Render only synthetic settings. Never print an operator's Compose environment.
set -euo pipefail
template=deploy/local/doppler.env.example
file=deploy/local/compose.yaml
diff -u <(sed -nE 's/^([A-Z_0-9]+)=.*/\1/p' "$template" | sort) \
    <(grep -oE '\$\{[A-Z_0-9]+' "$file" | cut -c3- | sort -u)

compose=(docker compose --env-file "$template" -f "$file" config)
fixture=(env -i PATH="$PATH" HOME="$HOME" POSTGRES_USER=fixture ATLAS_GRAFANA_USER=observer ATLAS_MAX_ARTIFACT_BYTES=8192 ATLAS_WORKER_CONCURRENCY=3)
for setting in POSTGRES_PASSWORD ATLAS_GRAFANA_PASSWORD; do
    if "${fixture[@]}" "$setting=fixture" "${compose[@]}" --quiet 2>/dev/null; then
        echo "Local startup must require both passwords" >&2
        exit 1
    fi
done
"${fixture[@]}" POSTGRES_PASSWORD='fixture:@/only' ATLAS_GRAFANA_PASSWORD=fixture-only "${compose[@]}" --format json | jq -e '
    .services as $s |
    ($s.postgis.environment.POSTGRES_USER == "fixture") and
    ($s.postgis.environment.POSTGRES_PASSWORD == "fixture:@/only") and
    ([$s.api,$s.worker,$s["migrate-atlas"],$s["migrate-reference"]] | all(
        .environment.PGUSER == "fixture" and .environment.PGPASSWORD == "fixture:@/only" and
        .environment.REFERENCE_DATABASE_URL == "postgres://postgis/reference?sslmode=disable")) and
    ($s.api.environment.ATLAS_DATABASE_URL == "postgres://postgis/atlas?sslmode=disable") and
    ($s.worker.environment.ATLAS_DATABASE_URL == null) and
    ($s.worker.environment.ATLAS_MAX_ARTIFACT_BYTES == "8192") and
    ($s.worker.environment.ATLAS_WORKER_CONCURRENCY == "3") and
    ($s.worker.environment.ATLAS_MAX_HEAVY_LOADS == "1") and
    ($s.worker.environment.ATLAS_LOADS_PER_HOST == "3") and
    (($s.worker.environment.ATLAS_HOST_LOAD_LIMITS | fromjson)["mft.rrc.texas.gov"] == 1) and
    ($s.grafana.environment.GF_SECURITY_ADMIN_USER == "observer") and
    ($s.grafana.environment.GF_SECURITY_ADMIN_PASSWORD == "fixture-only") and
    ($s.web.build.args | keys == ["VITE_APP_VERSION","VITE_CLERK_PUBLISHABLE_KEY"])
' >/dev/null
