#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C GIT_NO_REPLACE_OBJECTS=1

# SemVer with a mandatory v prefix and no +build metadata (invalid in an OCI tag).
release_version() {
    local number='(0|[1-9][0-9]*)' identifier pattern
    identifier="($number|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
    pattern="^v$number\.$number\.$number(-$identifier(\.$identifier)*)?$"
    [[ ${#1} -le 128 && $1 =~ $pattern ]]
}

verify_release_object() {
    local oid=$1 version=$2 sha=$3 signers=$4 header
    [[ $sha =~ ^[0-9a-f]{40}$ && $signers == /* && -s $signers && -f $signers ]] || return 1
    # Bind the signed name and direct commit target, even for a copied tag object.
    header=$(git cat-file tag "$oid" | sed -n '1,3p') || return 1
    [[ $header == "object $sha"$'\ntype commit\ntag '"$version" ]] || return 1
    [[ $(git cat-file -t "$sha") == commit ]] || return 1
    git merge-base --is-ancestor "$sha" refs/remotes/origin/main || return 1
    # Git detects the signature format from the object. Disable other backends
    # so a trusted workstation GPG key cannot substitute for a release SSH key.
    git -c gpg.ssh.allowedSignersFile="$signers" -c gpg.ssh.program=ssh-keygen \
        -c gpg.openpgp.program=false -c gpg.x509.program=false -c gpg.minTrustLevel=fully \
        verify-tag "$oid"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    if [[ $# != 3 ]] || ! release_version "$1"; then
        echo "Usage: $0 vMAJOR.MINOR.PATCH[-PRERELEASE] FULL_SHA /absolute/path/to/allowed_signers" >&2
        exit 1
    fi
    tag_object=$(git show-ref --verify --hash "refs/tags/$1")
    if ! verify_release_object "$tag_object" "$@"; then
        echo "Release tag failed SSH trust, identity or main ancestry checks" >&2
        exit 1
    fi
fi
