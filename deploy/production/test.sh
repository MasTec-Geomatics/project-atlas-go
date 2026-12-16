#!/usr/bin/env bash
# Render production definitions offline. Never read Doppler or start a container.
set -euo pipefail
cd "$(dirname "$0")"
digest=sha256:$(printf '%064d' 1)
fixture=(env -i PATH="$PATH" HOME="$HOME" ATLAS_DB_HOST=fixture.invalid
    ATLAS_API_USER=api ATLAS_API_PASSWORD=fixture ATLAS_WORKER_USER=worker ATLAS_WORKER_PASSWORD=fixture
    ATLAS_MIGRATE_USER=migrate ATLAS_MIGRATE_PASSWORD=fixture CLERK_JWT_KEY=fixture CLERK_ISSUER=https://fixture.invalid
    ATLAS_GRAFANA_PASSWORD=fixture)
for component in API WEB WORKER MIGRATE TRAEFIK ALLOY TEMPO PROMETHEUS GRAFANA LOKI; do
    fixture+=("${component}_IMAGE=ghcr.io/fixture/${component,,}@$digest")
done
render() {
    "${fixture[@]}" SLOT="${2:-blue}" docker compose --env-file ../local/doppler.env.example -f "$1.yaml" config --format json
}
for stack in slot worker migrate edge observability; do
    render "$stack" | jq -e '
        all(.services[];
            (.image | test("@sha256:[a-f0-9]{64}$")) and
            (has("build") | not) and
            all(.ports[]?; .host_ip=="127.0.0.1") and
            all(.environment // {} | to_entries[] | select(.key | endswith("_DATABASE_URL"));
                .value | contains("sslmode=verify-full&sslrootcert=/run/atlas/ca.pem")))
    ' >/dev/null
done
for slot in blue green; do
    render slot "$slot" | jq -e --arg slot "$slot" '
        (.services | keys) == ["api", "web"] and
        all(.services | to_entries[]; (.value.healthcheck != null) and
            (.key as $service | .value.networks.edge.aliases | index($service+"-"+$slot) != null))
    ' >/dev/null
done
render worker | jq -e '.services.worker.container_name=="atlas-production-worker" and .volumes.artifacts.external' >/dev/null
render observability | jq -e '(.services.alloy.networks | has("telemetry")) and .services.grafana.ports[0].host_ip=="127.0.0.1"' >/dev/null

# Exercise only the offline request path in isolated state with no signing keys.
temp=$(mktemp -d)
trap 'rm -f "$temp"/{release.sh,operations.lock,release.json,active.yaml}; rmdir "$temp"' EXIT
sed -e "s|^state=/var/lib/atlas$|state=$temp|" -e "s|^route=.*|route=$temp/active.yaml|" release.sh >"$temp/release.sh"
sha=$(printf '%040d' 1)
echo '{}' >"$temp/release.json"
echo "# blue $sha" >"$temp/active.yaml"
request() { bash "$temp/release.sh" request "$1" "$2" v0.1.0-rc.1 "$sha" "$temp/release.json" 42; }
[[ $(request stage green) == "atlas-production stage green v0.1.0-rc.1 $sha "*" 42 blue:$sha" ]]
[[ $(request switch green) != "$(request stage green)" ]]
if request stage blue 2>/dev/null || request switch other 2>/dev/null || request worker green 2>/dev/null; then
    exit 1
fi
