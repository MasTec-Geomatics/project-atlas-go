# Agent development in Atlas

Use one local checkout and one development image. Claude Code writes independent
acceptance tests, Codex implements changes with native subagents, and Claude
and CodeRabbit review the result. Just launches each role on demand and removes
the container when it exits. No agent daemon or Docker socket is needed.

## Install

The Go module, builder stage, development image and CI use Go 1.27.5.
The web development and verification runtime is Node 26.15.0.

Install mise, a C compiler and GDAL including `ogr2ogr` on the host. Read
`mise.toml`, then run `mise trust` for this clone and `mise install`. Use
`mise exec -- just ...` for the commands below unless mise is active.
Run `just deps` to download Go modules and install the frozen web lockfile.
The recipes invoke `sfw` explicitly. [Socket Firewall Free](https://docs.socket.dev/docs/socket-firewall-free)
supports npm for the agent CLIs. Its documented coverage excludes Go and
does not guarantee Bun filtering. Keep native checksum verification enabled.
Stop on a block. Keep both manifests and locks intact during verification.
Atlas requires no Python project or uv environment.

Use `doppler run -- just local-up` and `doppler run -- just local-down` with the development config on the host for the independent
[local stack](../deploy/local/README.md). The [quality gates](quality-gates.md)
use disposable test databases and require no running Atlas stack.

Use a trusted, standalone, non-sparse Git clone on Linux with Docker Engine and Compose v2
or newer, Bash, Git, jq, Just 1.59.0 and the Dev Containers CLI. Configure a Git
author in the clone. If you already use mise and Socket Firewall, you can run
`mise exec just@1.59.0 -- just init` or install the Dev Containers CLI with
`sfw npm install --global @devcontainers/cli` in your managed Node environment.
Only `just dev` and `just shell` need that CLI.

The image checks the mise binary and CodeRabbit installer against committed
SHA-256 digests before execution. When updating, verify the upstream release
and inspect any installer changes before updating the corresponding digest.

Review the Dockerfile, project tool configuration, recipes and hooks first.
Agent entry points reject `.env` and `.env.*` files anywhere in the working tree,
including ignored files and examples. Supply settings through Doppler or keep
environment files outside this checkout.

Keep credentials, private keys, sensitive .env files and credential-bearing
Git URLs out of the checkout, including ignored files. Several roles can read it.
Use a separate clean clone for work that has local secrets or nested clones.

```sh
just init          # enable local hooks, build, ensure volumes, print versions
just auth-status   # check existing logins
```

Run only the missing sign-ins. Follow each CLI's browser or device instructions
in your own terminal. Never paste login codes or tokens into agent prompts.

```sh
just login-codex
just login-claude
just login-coderabbit
just rabbit-org     # select MasTec-Geomatics in the shared Docker login
just auth-status
just review-usage
```

CodeRabbit login uses Docker's default bridge and mounts only the CodeRabbit
volume. Open the login URL in your browser. If sign-in does not finish
automatically, paste the fallback token or callback URL only into the
waiting login terminal. Treat both as secrets.

External Docker volumes `agentic-codex`, `agentic-claude` and
`agentic-coderabbit` survive rebuilds and are shared across trusted clones
on this Docker engine. Each role sees only its provider's state. The development
shell has none. Local CLIs contact their providers and may transmit source
and prompts. Check your organization's policy before use. No extra server
is required. GitHub Actions runs separately when enabled on GitHub.

### Upgrading an existing login

Each agent command checks only its own login volume before mounting it.
Building the image and opening the development shell require no login checks.
Use `just check-volumes` to inspect all providers or `just check-volumes claude`
to check one. These read-only, offline checks confirm that the image runs as
your host UID and check ownership of each nonempty volume.

If a check fails, verify `docker context show` and `id -u`. Use the original
owner's account and Docker context to keep using that login. For an authorized
UID migration, stop all users of the affected volume, take a protected backup
and have the owner migrate only entries belonging to the old UID, preserving
private modes and symlinks. Run `just build-dev` as the new owner, then recheck
the affected provider before using its login.
Rebuilding and signing in again cannot repair existing file ownership.

## Daily workflow

Run from the host. Start with a committed specification or an explicit task
and acceptance criteria. Replace the example paths with your project's.

```sh
git switch -c feat/export-report
just accept 'Cover the export contract in docs/export.md, including empty input.'
git diff
git -c core.fsmonitor=false status --ignore-submodules=all --short
# Inspect the new tests and confirm expected failures before committing them.
git add tests/acceptance
git commit -S -m 'test(export): cover the export contract' --trailer 'Co-authored-by: Claude <noreply@anthropic.com>'
before=$(git rev-parse HEAD)
just implement 'Implement docs/export.md. Include a Codex co-author trailer in each local commit. Delegate independent work and run applicable unit tests.'
# If recovery stops with "Unverified task commit", inspect the printed draft tip.
# Skip this block if the task was already signed and recovered.
(
set -e
read -r -p 'Full draft commit ID from recovery: ' draft
[[ "$draft" =~ ^[a-f0-9]{40}$ ]] || exit 1
branch=$(git symbolic-ref --short HEAD)
git log --show-signature --format=full -p "$before..$draft"
# Only after approving every unpublished, linear commit, replay on a detached host HEAD.
git rebase --force-rebase --gpg-sign "$before" "$draft"
signed=$(git rev-parse HEAD)
git switch "$branch"
just recover '' "$signed"
)
# End of optional replay.
git diff "$before" HEAD
git verify-commit $(git rev-list "$before"..HEAD)
just verify
just review main
just rabbit main
```

`just accept` returns a nonzero status when the suite fails. Check the output
to distinguish expected failures from authoring or infrastructure errors.
Run final verification from the trusted host after Codex exits. Start acceptance authoring, implementation and review with
a clean checkout. Commit or stash all tracked edits, including unstaged changes.
Include untracked work with `git stash push -u` or move it outside the checkout.
Ignored files in protected paths and Git index
flags that hide changes (`assume-unchanged`, `skip-worktree`) block authoring,
implementation and review. Inspect flagged files with `git ls-files -v` before clearing flags.
Fetch the intended base before implementation. The review commands resolve
`main` or `origin/main` to a merge-base commit. For other branches, record
the full commit ID before implementation and pass that ID to the review recipes.
They reject short hashes, other mutable refs, revision expressions
and empty comparisons. Claude reads the committed diff and checkout.
CodeRabbit receives the commit ID and applies its major
severity gate. Check `just review-usage` first. To prevent paid overages,
set [review continuation](https://docs.coderabbit.ai/changelog) to Off or
On demand in CodeRabbit and never approve credit use. Atlas checks for MasTec-Geomatics, available included reviews and inactive usage billing before launching a local review. The CLI recipe does
not request credits, but Automatic continuation can bill overages.
A missing review, quota error or incomplete result blocks completion. Follow the
[quality gates](quality-gates.md) for dispositions and remediation.
Group findings by cause and apply the [remediation process](../AGENTS.md#defect-investigation-and-remediation)
before delegating a fix. Reverify the affected paths and the final revision.
When installed, the CodeRabbit GitHub app reviews non-draft PRs and subsequent pushes with
the chill profile. Findings below major are advisory for automatic approval. Atlas disables automatic guideline
discovery so a PR cannot add review policy through a new instruction file.
The local CLI receives `AGENTS.md` and the quality contract explicitly.
Run the local reviews on the final revision before requesting a push.
An incomplete local review must be reported and retried before delivery.
The maintainer must inspect the revision and authorize any push or merge.
Automated verdicts can be influenced by the content being reviewed.
Sign every commit, including merges, and credit each contributing AI with a
`Co-authored-by` trailer. Keep signing keys and agent sockets on the host.
The disposable clone cannot sign with your key. Treat its local commits as
drafts until you review and sign them. Only rebase unpublished task commits.

The hooks check branch names and commit subjects. Use conventional subjects
for merge commits. Use `git revert --no-commit <ref>` followed by
`git commit -S -m 'revert: describe the change'` for reverts.

### Optional Greptile review

If your team uses [Greptile CLI](https://www.greptile.com/docs/code-review/greptile-cli),
sign in on the host with `greptile login`. Run `greptile config --json` to inspect
the effective settings. Before opening a PR, use `just greptile main` from a
clean checkout. This uses the agent mode of the host CLI and sends committed
changes to Greptile. It does not open a PR. The repository requests critical
logic feedback and supplies the engineering standards as context. Neither
`just init` nor verification requires Greptile or its credentials.

### Recovery

Before upgrading, finish any interrupted run with the previous template.
Codex works in a temporary, independent clone of the committed task branch.
It cannot see local edits, ignored files, stashes or other branches during
implementation. Commit all intended work on that branch before Codex exits.
Recovery fast-forwards the clean operator checkout without overwriting
ignored files. It removes the temporary clone on success, including ignored
build artifacts, private stashes, tags and other branches.

The host saves the original identities, branch, commit, main refs, shallow
boundaries and policy fingerprints outside the checkout. Keep the same host
account, filesystem and `XDG_STATE_HOME`. Avoid concurrent edits, fetches or
branch switches. Save the absolute marker path with
`just --evaluate CODEX_BASELINE` before starting. A same-filesystem rename
preserves it.

If interrupted, wait for Codex to exit. Inspect the host-owned marker and
pending work. Use only a trusted marker from this run. If the original
checkout is suspect, set `marker` to the saved absolute path in a trusted
replacement clone instead. Run this block together from the trusted root.
Stop if any check fails. Never load the task's recipes, hooks or nested repos.

```bash
marker="${marker:-$(just --evaluate CODEX_BASELINE)}"
(
  set -eu
  cat "$marker"
  before="$(sed -n '2p' "$marker")"
  store="$(sed -n '5p' "$marker")"
  [[ "$store" =~ ^task\.[[:alnum:]]{8}$ ]]
  task="$(dirname "$marker")/$store"
  [[ -d "$task/.git" && ! -L "$task" && ! -L "$task/.git" ]]
  just --justfile "$PWD/justfile" --working-directory "$task" _check-memory
  git -C "$task" --no-pager --no-replace-objects log --oneline "$before..HEAD"
  git -C "$task" --no-pager --no-replace-objects diff --no-ext-diff --no-textconv "$before" HEAD
  git -C "$task" -c core.fsmonitor=false status --ignore-submodules=all --short
)
```

Inspect unexpected changes and preserve unfinished work before continuing.
Resolve pending edits in their respective checkouts. Run `just recover` in
the original, then `just verify`. If a fetch moved a base, preserve its new tip
on another branch before restoring the recorded ref with
`git update-ref <full-ref> <saved-id> <current-id>`. Fetch again after recovery.

#### If the original checkout or Git directory was replaced

Keep the original checkout, marker and temporary clone until the transfer is
verified. Never edit the marker or run commands from a suspect checkout.
In a fresh trusted clone or verified backup containing the starting commit,
check out the branch on line one of the marker at the commit on line two. Reproduce the recorded
local and remote main refs (including absent refs) and shallow boundaries.
Stop if you cannot establish that baseline.

```bash
# In the clean trusted clone, using the original absolute marker path
before="$(sed -n '2p' "$marker")"
just hooks build-dev && just recover "$marker" && just verify &&
  git log --oneline "$before..HEAD" &&
  git diff --no-ext-diff --no-textconv "$before" HEAD
```

Both paths compare the saved base and policy snapshots, check the protected
diff and each incoming commit message and signature, and require fast-forward ancestry.
If verification stops on unsigned drafts, use the signed replay above. For transfer,
supply the absolute marker in place of the empty first argument. Recovery compares
every replayed tree, author name, email and message in order before advancing.
Configure Git signature verification on the trusted host, including an allowed
signers file for SSH keys.
Transfer leaves the original evidence intact. Compare the resulting tip and
diff with the inspected task. After verification, use the trusted clone
going forward and archive the original checkout with its entire state
directory (marker and task clone). Never clear a marker to resume work
in a checkout that failed identity checks.

Use `just` to list commands. `just shell` opens the optional persistent Dev
Container. `just stop` removes that development environment. Run roles in
sequence so they see a stable checkout. Codex may create isolated Git worktrees
inside its own container for parallel work and must integrate results before
it exits. Create worktrees outside the checkout, for example under `/tmp`.
Keep nested repositories and initialized submodules outside the agent
checkout. Recovery rejects changes to gitlinks and submodule configuration.
Untracked reviewer instructions also block recovery and review, including
inside ignored directories except the masked Bun dependency tree. Changes outside the mounted workspace are ephemeral.

## Boundaries and troubleshooting

The Codex architecture and security roles have instructions to investigate
without editing files. [Native subagents](https://learn.chatgpt.com/docs/agent-configuration/subagents)
inherit the parent session’s permissions. All Codex roles share the disposable
clone and its mount restrictions. Use the independent Claude reviewer for
a review that Docker enforces as read-only.

- The containers run as a non-root user with all capabilities dropped and
  privilege escalation disabled. Codex runs without an inner sandbox inside
  this container because nested namespace creation can fail under Docker.
  Never copy that invocation onto the host. It can write only its temporary clone and
  provider state on mounted storage. The Codex mount protects .git/config, hooks, .gitattributes,
  justfile, mise.toml and tool configuration. Commit changes to these and
  acceptance tests before implementation. Check host-executable files before running
  them on the host. Containers use only the project mise.toml and global
  tools. Keep CLAUDE.local.md outside this checkout. Codex cannot edit the
  mounted reviewer instructions, review policy, quality contract, ADRs or
  GitHub workflows.
- Claude can write only the acceptance directory in the checkout.
  Both Claude roles disable automatic memory and have no shell tools. After it exits, `just accept` runs the suite
  in a fresh acceptance container with read-only source, no provider
  volumes and only loopback networking. Codex sees the acceptance directory read-only.
  Both reviewers have read-only checkout mounts. Claude denies
  unlisted tool operations without prompting. A denied operation or missing
  test output needs investigation even when a CLI exits successfully.
- For stale tooling or a missing image, run `just stop`, `just init` and
  `just versions`. Run `just validate` for Compose errors. Direct Dev Container launch synchronizes the shell UID on Linux. Rebuild
  the agent image with `just build-dev` after a UID change. Use a normal clone
  with a .git directory since linked host worktrees reference outside paths.
- For authentication failures check the active Docker context,
  `just check-volumes` and `just auth-status`. Reauthenticate only the affected provider.
  Never delete volumes to repair a login. If CodeRabbit has no included
  reviews left, wait for reset. Never authorize paid review credits.
