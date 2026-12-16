# Atlas releases

[Contribute on short-lived branches](../CONTRIBUTING.md). Main is the stable integration trunk. Pull requests and pushes to main run verification only. There are no permanent deployment branches. A hotfix goes through the same review and release process. Only the owner can authorize a release or switch. Agents may prepare and verify changes but must never approve, sign or dispatch a release independently.

## Versions and controls

Use SemVer with a lowercase `v`. The first Go candidate is `v0.1.0-rc.1`. Increment the candidate number for corrections. The accepted initial release is `v0.1.0`. Use `v0.1.x` for compatible fixes, `v0.x.0` for new minor versions and `v1.0.0` for the first stable major. After 1.0 increment the major for incompatible contracts. Document pre-1.0 compatibility explicitly. Dot-separated prerelease identifiers are supported. OCI tags limit the name to 128 characters and exclude SemVer build metadata.

Review these repository settings before the first release and after any identity change.

- Keep main protected with signed commits, PR review and no force push or deletion. Require successful API, Web and Verify checks before selecting a release. Ensure the source SHA is GitHub-verified. Protect workflow and deployment changes through owner review.
- Keep both active tag rulesets on `v*`. Only owner `hbabb` can bypass creation restrictions. Nobody bypasses the separate update, force-push and deletion restrictions. Keep immutable releases enabled. Never reuse a version, including after a failed release.
- Keep environments `release` and `production` restricted to branch `main` with only `hbabb` as required reviewer. Disable admin bypass. The sole owner must be able to review their own dispatch. Require separate owner approval for switching traffic after smoke testing. No SSH private key, Doppler token, production credential or deployment runner belongs in these workflows.
- Repository variables `RELEASE_OWNER_ID` and `RELEASE_ALLOWED_SIGNERS` identify the authorized GitHub account and trusted SSH public key in Git allowed-signers format. Only the owner's 1Password key is pinned. Verify its fingerprint out of band. Rotate through an explicit owner decision, including consideration of retained rollback releases. Never derive trust from the tag or accept all commit signers.
- Set `VITE_CLERK_PUBLISHABLE_KEY` to the production Clerk **publishable** key matching the approved origin. This value ships in the web bundle. Keep all secret configuration in [Doppler](../deploy/production/README.md#production-doppler-configuration). Allow the repository workflow to write its four GHCR packages, attestations and releases with the job-scoped token. Grant the operator read access. Keep package digests needed for rollback out of cleanup policies.

## First release commands

Only the authorized owner runs this procedure. Wait for the release PR to merge and all three checks on the exact main SHA to pass. Pause merges during publication. Use a clean trusted checkout with the owner's 1Password SSH agent, Git, GitHub CLI, jq and Bash. Verify `gh auth status` points to the owner. Check the pinned fingerprint against 1Password. These commands fetch only the registered public signing key. Production hosts must provision their own trusted copy outside the checkout.

```bash
set -euo pipefail
repo=MasTec-Geomatics/project-atlas-go
version=v0.1.0-rc.1
git fetch origin main:refs/remotes/origin/main
git switch main
git merge --ff-only refs/remotes/origin/main
sha=$(git rev-parse refs/remotes/origin/main)
[[ $(git rev-parse HEAD) == "$sha" && -z $(git status --porcelain) ]]
[[ $(gh api "repos/$repo/commits/$sha" --jq .commit.verification.verified) == true ]]
gh run list -R "$repo" --commit "$sha" --event push
work=$(mktemp -d)
gh api users/hbabb/ssh_signing_keys --jq '.[] | select(.id == 1235188) | .key' >"$work/owner.pub"
[[ $(ssh-keygen -lf "$work/owner.pub" | awk '{print $2}') == SHA256:KwEW0FOju6Ykg0GJ8GWjAflOKiwSXr2v8Zaw49geLn4 ]]
printf 'hbabb namespaces="git" %s\n' "$(cat "$work/owner.pub")" >"$work/signers"
git ls-remote --tags origin "refs/tags/$version" >"$work/existing"
[[ ! -s "$work/existing" ]]
just verify
```

Review the run list against the selected SHA, [readiness record](release-readiness.md), schema changes and rollback plan. Complete these signed sections in the editor, including actual PR and issue links. State explicitly when no issues or migrations apply. After explicit release approval, in the same shell run the following.

```bash
printf '%s\n' "Atlas $version" '' 'Summary: ' 'Pull requests and issues: ' 'Migrations: ' 'Limitations: ' 'Rollback: ' >"$work/notes"
"${EDITOR:-vi}" "$work/notes"
for heading in Summary 'Pull requests and issues' Migrations Limitations Rollback; do
  grep -Eq "^$heading: +[^[:space:]]" "$work/notes"
done
git -c gpg.format=ssh -c user.signingkey="$work/owner.pub" tag -s -F "$work/notes" "$version" "$sha"
scripts/release/verify-tag.sh "$version" "$sha" "$work/signers"
git push origin "refs/tags/$version:refs/tags/$version"
gh workflow run images.yml -R "$repo" --ref main -f version="$version" -f publish=true
```

Inspect the requested run, source SHA and checks before approving the release environment jobs in Actions. No tag push starts a release. For a **build rehearsal only**, dispatch with `publish=false` on main without creating a tag. That path tests the version, gates, four builds and SBOM generation without publication.

## Publication and authorization

[images.yml](../.github/workflows/images.yml) requires a trusted signed annotated tag naming the exact verified main commit for publication. It runs `just verify`, then builds all four images without registry write access. The release jobs push the coordinated builds only after approval. Each GHCR image has a version tag, full commit and source URL in OCI labels. The release manifest binds the version and commit to each image digest. Deploy only by digest.

Cosign signs each digest using the workflow's short-lived GitHub OIDC identity. GitHub attestations bind build provenance and SPDX JSON SBOMs to that digest. Verification restricts the certificate issuer, workflow, branch, source commit and hosted runner and checks labels on the digest-pulled images. See [GitHub attestations](https://github.com/actions/attest), [GitHub CLI verification](https://cli.github.com/manual/gh_attestation_verify) and [Sigstore verification](https://docs.sigstore.dev/cosign/verifying/verify/).

Only after verification does the workflow create a GitHub Release with generated changes, signed operator notes, verification link, `release.json` and four SBOMs. Prereleases are flagged. A registry or attestation failure may leave partial packages. Keep them out of production. Preserve the failed run, investigate and use a fresh version. Never replace a signed tag. The release is independent of production authorization.

After a separate decision to stage a published release, the owner can dispatch the protected authorization check with the selected commit and version.

```bash
gh workflow run deploy.yml -R "$repo" --ref main -f version="$version" -f sha="$sha"
```

Review and approve the production environment. The job verifies the immutable GitHub release asset, tag, signatures, provenance and images. It has no server credentials. Use its successful run ID in the [Vultr operator procedure](../deploy/production/README.md). The host repeats verification before each action. A switch always requires its own owner signature after staging.
