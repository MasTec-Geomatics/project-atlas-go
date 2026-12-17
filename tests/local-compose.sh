#!/usr/bin/env bash
# Render only synthetic settings. Never print an operator's Compose environment.
set -euo pipefail
template=deploy/local/doppler.env.example
file=deploy/local/compose.yaml
diff -u <(sed -nE 's/^([A-Z_0-9]+)=.*/\1/p' "$template" | sort) \
    <(grep -oE '\$\{[A-Z_0-9]+' "$file" | cut -c3- | sort -u)

compose=(docker compose --env-file "$template" -f "$file" config)
fixture=(env -i PATH="$PATH" HOME="$HOME" POSTGRES_USER=fixture ATLAS_GRAFANA_USER=observer ATLAS_MAX_ARTIFACT_BYTES=8192 ATLAS_WORKER_CONCURRENCY=3)
fixture+=(POSTGRES_PASSWORD='fixture:@/only' ATLAS_GRAFANA_PASSWORD=fixture-only ATLAS_API_PASSWORD=ordinary-only ATLAS_IAM_PASSWORD=admin-only)
fixture+=(ATLAS_ETL_PASSWORD=etl-only ATLAS_IAM_WORKER_PASSWORD=iam-only ATLAS_EXECUTOR_PASSWORD=executor-only)
fixture+=(ATLAS_IAM_AUTHORITY_PASSWORD=approval-only ATLAS_IAM_WORKER_AUTHORITY_PASSWORD=dispatch-only)
for setting in POSTGRES_PASSWORD ATLAS_GRAFANA_PASSWORD ATLAS_API_PASSWORD ATLAS_IAM_PASSWORD \
    ATLAS_ETL_PASSWORD ATLAS_IAM_WORKER_PASSWORD ATLAS_EXECUTOR_PASSWORD \
    ATLAS_IAM_AUTHORITY_PASSWORD ATLAS_IAM_WORKER_AUTHORITY_PASSWORD; do
    if "${fixture[@]}" "$setting=" "${compose[@]}" --quiet 2>/dev/null; then
        echo "Local startup must require $setting" >&2
        exit 1
    fi
done
"${fixture[@]}" "${compose[@]}" --format json | jq -e '
    .services as $s |
    ($s.postgis.environment.POSTGRES_USER == "fixture") and
    ($s.postgis.environment.POSTGRES_PASSWORD == "fixture:@/only") and
    ([$s["migrate-atlas"],$s["migrate-reference"]] | all(
        .environment.PGUSER == "fixture" and .environment.PGPASSWORD == "fixture:@/only" and
        .environment.REFERENCE_DATABASE_URL == "postgres://postgis/reference?sslmode=verify-full&sslrootcert=/db/ca.crt")) and
    ($s.api.environment.PGUSER == "atlas_api" and $s.api.environment.PGPASSWORD == "ordinary-only") and
    ($s.api.environment.ATLAS_IAM_USER == "atlas_iam" and $s.api.environment.ATLAS_IAM_PASSWORD == "admin-only") and
    ($s.api.environment.ATLAS_IAM_AUTHORITY_PASSWORD == "approval-only") and
    ($s["api-grants"].environment.ATLAS_IAM_AUTHORITY_PASSWORD == "approval-only") and
    ($s["api-grants"].environment.ATLAS_IAM_WORKER_AUTHORITY_PASSWORD == "dispatch-only") and
    ($s.api.environment.REFERENCE_DATABASE_URL == "postgres://postgis/reference?sslmode=verify-full&sslrootcert=/db/ca.crt") and
    ($s.api.environment | all(. != "fixture:@/only")) and
    ($s.api.depends_on["api-grants"].condition == "service_completed_successfully") and
    ($s | del(.api, .["api-grants"]) | all(.[]; (.environment // {}) | all(. != "admin-only" and . != "ordinary-only" and . != "approval-only"))) and
    ($s.api.environment.ATLAS_DATABASE_URL == "postgres://postgis/atlas?sslmode=verify-full&sslrootcert=/db/ca.crt") and
    ($s.worker.environment.PGUSER == "atlas_etl_worker" and $s.worker.environment.PGPASSWORD == "etl-only") and
    ($s["iam-worker"] as $iam |
        $iam.build.target == "iam-worker" and $iam.ports == null and
        $iam.environment.PGUSER == "atlas_iam_worker" and $iam.environment.PGPASSWORD == "iam-only" and
        $iam.environment.ATLAS_IAM_WORKER_AUTHORITY_PASSWORD == "dispatch-only" and
        $iam.environment.ATLAS_EXECUTOR_USER == "atlas_iam_executor" and
        $iam.environment.ATLAS_EXECUTOR_PASSWORD == "executor-only" and
        $iam.environment.ATLAS_DATABASE_URL == $s.api.environment.ATLAS_DATABASE_URL and
        $s.api.environment.ATLAS_IAM_ENDPOINT == "https://iam-worker:8443" and
        ([$iam,$s.worker] | all(
            .depends_on["api-grants"].condition == "service_completed_successfully" and
            .environment.REFERENCE_DATABASE_URL == $s.api.environment.REFERENCE_DATABASE_URL and
            (.environment | all(. != "fixture:@/only")))) and
        ([$iam,$s.api] | all(.environment.ATLAS_IAM_KEY == "/tls/tls.key" and
            .environment.ATLAS_IAM_CERT == "/tls/tls.crt" and .environment.ATLAS_IAM_CA == "/tls/ca.crt"))) and
    ($s | del(.["api-grants"], .["iam-worker"]) | all(.[]; (.environment // {}) | all(. != "iam-only" and . != "executor-only" and . != "dispatch-only"))) and
    ($s | del(.["api-grants"], .worker) | all(.[]; (.environment // {}) | all(. != "etl-only"))) and
    (["api", "iam-worker", "postgis"] | all(. as $name |
        ($s[$name].volumes | any(.source == ($name + "-tls") and .target == "/tls" and .read_only)) and
        ($s | del(.[$name],.tls) | all(.[]; (.volumes // []) | all(.source != ($name + "-tls")))))) and
    ($s.api.environment.ATLAS_HTTPS_CERT == "/https/tls.crt" and
        $s.api.environment.ATLAS_HTTPS_KEY == "/https/tls.key" and
        ($s.api.volumes | any(.source == "api-https" and .target == "/https" and .read_only)) and
        ($s.api.ports | any(.host_ip == "127.0.0.1" and .published == "8444" and .target == 8444)) and
        ($s | del(.api,.tls) | all(.[]; (.volumes // []) | all(.source != "api-https")))) and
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
