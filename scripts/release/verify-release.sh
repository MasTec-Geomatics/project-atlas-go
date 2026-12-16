#!/usr/bin/env bash
set -euo pipefail
version=${1:?version}
sha=${2:?source commit}
manifest=${3:?release.json}
repo=MasTec-Geomatics/project-atlas-go
dir=$(dirname "$0")
"$dir/verify-tag.sh" "$version" "$sha" "${ATLAS_ALLOWED_SIGNERS:?trusted SSH signer file}" >&2
gh release verify "$version" -R "$repo" >&2
[[ $(basename "$manifest") == release.json ]]
gh release verify-asset "$version" "$manifest" -R "$repo" >&2
exec "$dir/verify-images.sh" "$version" "$sha" "$manifest"
