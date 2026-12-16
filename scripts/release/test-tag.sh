#!/usr/bin/env bash
# Test the parser and signature checks without creating a release tag or publishing refs.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=scripts/release/verify-tag.sh
source "$root/scripts/release/verify-tag.sh"

reject() {
    if "$@" >/dev/null 2>&1; then
        echo "Unexpected success: $*" >&2
        exit 1
    fi
}

for version in v0.1.0-rc.1 v0.1.0 v1.2.3-alpha-2.0.01a v1.0.0; do
    release_version "$version"
done
for version in 0.1.0 v0.1 v01.1.0 v1.01.0 v1.0.00 v1.0.0-rc.01 v1.0.0- v1.0.0-rc..1 v1.0.0+build v1.0.0-rc/1 "v1.0.0-$(printf '%0122d' 1)"; do
    reject release_version "$version"
done

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git_vars=$(git rev-parse --local-env-vars)
while read -r name; do unset "$name"; done <<<"$git_vars"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
git init -q -b main "$tmp/repo"
cd "$tmp/repo"
git config user.name Fixture
git config user.email fixture@example.invalid
for role in trusted other; do
    ssh-keygen -q -t ed25519 -N '' -f "$tmp/$role"
    printf 'fixture namespaces="git" %s\n' "$(cat "$tmp/$role.pub")" >"$tmp/$role.allowed"
done
git config gpg.format ssh
git config user.signingkey "$tmp/trusted"
git config commit.gpgsign true
git commit -q --allow-empty -m 'test: fixture'
sha=$(git rev-parse HEAD)
git update-ref refs/remotes/origin/main "$sha"
git commit -q --allow-empty -m 'test: outside main'
other=$(git rev-parse HEAD)

# Unreferenced fixture objects exercise Git's real signature verifier.
fixture() {
    printf 'object %s\ntype commit\ntag fixture\ntagger Fixture <fixture@example.invalid> 1700000000 +0000\n\ntest\n' "$1" >"$tmp/content"
    ssh-keygen -Y sign -q -n git -f "$tmp/trusted" <"$tmp/content" >"$tmp/signature"
    cat "$tmp/content" "$tmp/signature" | git hash-object -w -t tag --stdin
}
allowed="$tmp/trusted.allowed"
oid=$(fixture "$sha")
verify_release_object "$oid" fixture "$sha" "$allowed"
reject verify_release_object "$oid" fixture "$sha" "$tmp/other.allowed"
reject verify_release_object "$oid" fixture "$sha" "$tmp/missing"
reject verify_release_object "$oid" renamed "$sha" "$allowed"
reject verify_release_object "$oid" fixture "$other" "$allowed"
reject verify_release_object "$sha" fixture "$sha" "$allowed"
reject verify_release_object "$(git hash-object -w -t tag "$tmp/content")" fixture "$sha" "$allowed"
reject verify_release_object "$(fixture "$other")" fixture "$other" "$allowed"
reject "$root/scripts/release/verify-tag.sh" v0.1.0-rc.1 "$sha" "$allowed"
git switch -q -c hotfix/example
"$root/.githooks/pre-commit"

# No network access or publication path on a rehearsal or a rejected dispatch.
export VERSION=v0.1.0-rc.1 GITHUB_REF=refs/heads/main GITHUB_SHA="$other" PUBLISH=false
"$root/scripts/release/check-candidate.sh"
reject env GITHUB_REF=refs/heads/other "$root/scripts/release/check-candidate.sh"
reject env PUBLISH=true RELEASE_OWNER_ID=42 GITHUB_ACTOR_ID=13 "$root/scripts/release/check-candidate.sh"
