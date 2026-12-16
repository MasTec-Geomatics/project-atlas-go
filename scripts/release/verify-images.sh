#!/usr/bin/env bash
# Stdout is strictly the four verified Compose assignments.
set -euo pipefail
version=${1:?version}
sha=${2:?source commit}
manifest=${3:?manifest}
repo=MasTec-Geomatics/project-atlas-go
workflow=$repo/.github/workflows/images.yml
# shellcheck source=scripts/release/verify-tag.sh
source "$(dirname "$0")/verify-tag.sh"
release_version "$version"
[[ $sha =~ ^[a-f0-9]{40}$ ]]
jq -es --arg version "$version" --arg sha "$sha" '
    length == 1 and (.[0] |
    .version == $version and .commit == $sha and
    (.images | keys == ["api","migrate","web","worker"] and
        all(.[]; type == "string" and test("^sha256:[a-f0-9]{64}\\z"))))' "$manifest" >/dev/null
policy=(--repo "$repo" --signer-workflow "$workflow" --source-digest "$sha" --source-ref refs/heads/main --deny-self-hosted-runners)
verified=()
for component in api web worker migrate; do
    name=ghcr.io/${repo,,}-$component
    digest=$(jq -r --arg key "$component" '.images[$key]' "$manifest")
    ref=$name@$digest
    cosign verify --certificate-identity "https://github.com/$workflow@refs/heads/main" \
        --certificate-oidc-issuer https://token.actions.githubusercontent.com "$ref" >/dev/null
    gh attestation verify "oci://$ref" "${policy[@]}" >&2
    gh attestation verify "oci://$ref" "${policy[@]}" --predicate-type https://spdx.dev/Document >&2
    docker pull "$ref" >&2
    docker image inspect "$ref" | jq -e --arg sha "$sha" --arg version "$version" --arg src "https://github.com/$repo" '
        .[0].Config.Labels | .["org.opencontainers.image.revision"] == $sha and
        .["org.opencontainers.image.source"] == $src and .["org.opencontainers.image.version"] == $version' >/dev/null
    verified+=("${component^^}_IMAGE=$ref")
done
printf '%s\n' "${verified[@]}"
