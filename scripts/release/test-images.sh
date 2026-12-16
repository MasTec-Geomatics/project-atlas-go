#!/usr/bin/env bash
# Offline wiring tests only. No registry, GitHub or Docker daemon access.
set -euo pipefail
dir=$(dirname "$0")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export PATH="$tmp:$PATH" SHA=0123456789012345678901234567890123456789 VERSION=v0.1.0-rc.1
digest="sha256:$(printf '%064d' 1)"
manifest=$tmp/release.json
jq -n --arg sha "$SHA" --arg version "$VERSION" --arg d "$digest" \
    '{version:$version,commit:$sha,images:{api:$d,worker:$d,migrate:$d,web:$d}}' >"$manifest"

cat >"$tmp/gh" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ "$*" == "attestation verify oci://ghcr.io/mastec-geomatics/project-atlas-go-"*"@sha256:"*"--signer-workflow MasTec-Geomatics/project-atlas-go/.github/workflows/images.yml --source-digest $SHA --source-ref refs/heads/main --deny-self-hosted-runners"* ]] || exit 1
if [[ "$*" == *"--predicate-type https://spdx.dev/Document" ]]; then
    [[ ${FAIL:-} != sbom ]]
else
    [[ ${FAIL:-} != provenance ]]
fi
STUB
cat >"$tmp/cosign" <<'STUB'
#!/usr/bin/env bash
[[ "$*" == "verify --certificate-identity https://github.com/MasTec-Geomatics/project-atlas-go/.github/workflows/images.yml@refs/heads/main --certificate-oidc-issuer https://token.actions.githubusercontent.com ghcr.io/"*"@sha256:"* && ${FAIL:-} != signature ]]
STUB
cat >"$tmp/docker" <<'STUB'
#!/usr/bin/env bash
if [[ $1 == pull ]]; then
    [[ ${FAIL:-} != digest ]]
else
    [[ "$*" == 'image inspect '* && ${FAIL:-} != labels ]] || exit 1
    jq -n --arg sha "$SHA" --arg version "$VERSION" '[{Config:{Labels:{
        "org.opencontainers.image.version":$version,
        "org.opencontainers.image.revision":$sha,
        "org.opencontainers.image.source":"https://github.com/MasTec-Geomatics/project-atlas-go"}}}]'
fi
STUB
chmod +x "$tmp"/{cosign,gh,docker}
verify() {
    "$dir/verify-images.sh" "$VERSION" "$SHA" "$manifest" >"$tmp/result"
}
verify
for component in api web worker migrate; do
    grep -Fxq "${component^^}_IMAGE=ghcr.io/mastec-geomatics/project-atlas-go-$component@$digest" "$tmp/result"
done
for failure in signature provenance sbom labels digest; do
    if FAIL=$failure verify || [[ -s $tmp/result ]]; then exit 1; fi
done
for filter in 'del(.images.worker)' '.images.api="latest"' '.commit="wrong"' '.version="wrong"'; do
    jq "$filter" "$manifest" >"$tmp/bad"
    if "$dir/verify-images.sh" "$VERSION" "$SHA" "$tmp/bad"; then exit 1; fi
done
