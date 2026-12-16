#!/usr/bin/env bash
# Called on a full checkout of the workflow_dispatch main commit.
set -euo pipefail
# shellcheck source=scripts/release/verify-tag.sh
source "$(dirname "$0")/verify-tag.sh"
release_version "${VERSION:?}"
[[ $GITHUB_REF == refs/heads/main && $(git rev-parse HEAD) == "$GITHUB_SHA" ]]
if [[ $PUBLISH == false ]]; then exit 0; fi
[[ $PUBLISH == true && $GITHUB_ACTOR_ID == "${RELEASE_OWNER_ID:?}" && $GITHUB_ACTOR == "$GITHUB_TRIGGERING_ACTOR" ]]
[[ $(git rev-parse refs/remotes/origin/main) == "$GITHUB_SHA" ]]
[[ $GITHUB_REPOSITORY == MasTec-Geomatics/project-atlas-go ]]
[[ $(gh api "repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA" --jq '.commit.verification.verified') == true ]]
printf '%s\n' "${RELEASE_ALLOWED_SIGNERS:?}" >"$RUNNER_TEMP/signers"
"$(dirname "$0")/verify-tag.sh" "$VERSION" "$GITHUB_SHA" "$RUNNER_TEMP/signers"
# Use the owner's signed annotation as the human-authored release notes.
git for-each-ref --format='%(contents:subject)%0a%0a%(contents:body)' "refs/tags/$VERSION" >release-notes.md
for heading in Summary 'Pull requests and issues' Migrations Limitations Rollback; do
    grep -Eq "^$heading: +[^[:space:]]" release-notes.md || {
        echo "Missing signed section: $heading" >&2; exit 1
    }
done
# A draft from a failed finalization also requires manual investigation.
gh api --paginate "repos/$GITHUB_REPOSITORY/releases?per_page=100" --jq '.[].tag_name' >"$RUNNER_TEMP/releases"
if grep -Fxq "$VERSION" "$RUNNER_TEMP/releases"; then
    echo "Release version already exists" >&2
    exit 1
fi
