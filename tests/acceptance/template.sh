#!/usr/bin/env bash

# Acceptance tests for the Git hooks that enforce the "Version Control" rules
# in AGENTS.md: branch naming and Conventional Commits 1.0.0.
#
# Every case runs a real `git commit` in its own disposable repository, so only
# observable behavior (commit created or refused) is asserted.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Isolate from the caller's repository and Git configuration.
git_vars="$(git rev-parse --local-env-vars)"
while read -r name; do unset "$name"; done <<<"$git_vars"
export HOME="$work" XDG_CONFIG_HOME="$work" LC_ALL=C
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.invalid

total=0
failed=0

# check accept|reject BRANCH MESSAGE
check() {
    local expected="$1" branch="$2" message="$3" repo output actual=reject

    total=$((total + 1))
    repo="$work/repo-$total"

    # Setup errors abort the run: they are not test results.
    git init --quiet --template= --initial-branch="$branch" "$repo"
    cp -Rp "$root/.githooks" "$repo/.githooks"
    git -C "$repo" config core.hooksPath .githooks

    if output="$(git -C "$repo" commit --allow-empty -m "$message" 2>&1)"; then
        actual=accept
    fi

    # A refused commit must leave no commit behind, and vice versa.
    if git -C "$repo" rev-parse --quiet --verify HEAD >/dev/null; then
        [[ "$actual" == accept ]] || actual="reject-but-committed"
    else
        [[ "$actual" == reject ]] || actual="accept-but-no-commit"
    fi

    if [[ "$actual" != "$expected" ]]; then
        failed=$((failed + 1))
        printf 'FAIL: expected %s, got %s: branch=%q message=%q\n%s\n' \
            "$expected" "$actual" "$branch" "$message" "$output" >&2
    fi
}

types=(feat fix docs style refactor perf test build ci chore revert)

# Every allowed type works as a branch prefix and as a commit type.
for type in "${types[@]}"; do
    check accept "$type/valid-name" "$type: add thing"
    check accept "$type/valid-name" "$type(scope): add thing"
done

# Branch descriptions: kebab-case boundaries.
for branch in feat/a feat/api2 fix/2-retries chore/one-two-three; do
    check accept "$branch" 'chore: add thing'
done

for branch in \
    topic \
    feat \
    feature/add-thing \
    Feat/add-thing \
    feat-add-thing \
    feat/Add-thing \
    feat/add_thing \
    feat/add.thing \
    feat/-add-thing \
    feat/add-thing- \
    feat/add--thing \
    feat/add/thing \
    user/feat/add-thing; do
    check reject "$branch" 'chore: add thing'
done

# Breaking changes and bodies.
check accept feat/valid-name 'feat!: drop old interface'
check accept feat/valid-name 'feat(api)!: drop old interface'
check accept feat/valid-name $'feat: add thing\n\nExplain why.'
check accept feat/valid-name \
    $'feat: change interface\n\nBREAKING CHANGE: old clients must upgrade.'

# Malformed subjects.
for message in \
    'add thing' \
    'feat add thing' \
    'feat:add thing' \
    'feat : add thing' \
    'feat:' \
    'feat: ' \
    ': add thing' \
    '(api): add thing' \
    'feat(): add thing' \
    'feat(api: add thing' \
    'feat (api): add thing' \
    'feat!(api): add thing' \
    ' feat: add thing' \
    $'add thing\n\nfeat: valid line in the body only'; do
    check reject feat/valid-name "$message"
done

# The cases below need existing history. prepare BRANCH creates a repository in
# $repo with one commit; hooks are enabled separately, after the fixture is
# built, so that fixture commits are never subject to them.
prepare() {
    total=$((total + 1))
    repo="$work/repo-$total"
    git init --quiet --template= --initial-branch="$1" "$repo"
    fixture_commit 'chore: base'
}

fixture_commit() {
    git -C "$repo" commit --quiet --allow-empty -m "$1"
}

enable_hooks() {
    cp -Rp "$root/.githooks" "$repo/.githooks"
    git -C "$repo" config core.hooksPath .githooks
}

# expect accept|reject LABEL GIT_ARGS...
# Runs a Git command in $repo and observes whether it moved HEAD.
expect() {
    local expected="$1" label="$2" before after output status=0 actual
    shift 2

    before="$(git -C "$repo" rev-parse --verify HEAD)"
    output="$(GIT_EDITOR=true git -C "$repo" "$@" 2>&1)" || status=$?
    after="$(git -C "$repo" rev-parse --verify HEAD)"

    if ((status == 0)) && [[ "$after" != "$before" ]]; then
        actual=accept
    elif ((status != 0)) && [[ "$after" == "$before" ]]; then
        actual=reject
    else
        actual="exit-$status-with-unexpected-HEAD"
    fi

    if [[ "$actual" != "$expected" ]]; then
        failed=$((failed + 1))
        printf 'FAIL: %s: expected %s, got %s: subject=%q\n%s\n' \
            "$label" "$expected" "$actual" \
            "$(git -C "$repo" log -1 --format=%s)" "$output" >&2
    fi
}

# main is exempt from branch naming, but not from commit message rules.
check accept main 'chore: add thing'
check reject main 'add thing'

# Detached HEAD is exempt from branch naming, even when detached from a branch
# whose name would be refused. Commit message rules still apply.
for case in 'accept|chore: add thing' 'reject|add thing'; do
    prepare topic
    git -C "$repo" checkout --quiet --detach
    enable_hooks
    expect "${case%%|*}" 'detached HEAD commit' \
        commit --allow-empty -m "${case#*|}"
done

# prepare_merge: feat/valid-name and feat/side have diverged.
prepare_merge() {
    prepare feat/valid-name
    git -C "$repo" switch --quiet -c feat/side
    fixture_commit 'chore: side'
    git -C "$repo" switch --quiet feat/valid-name
    fixture_commit 'chore: target'
    enable_hooks
}

# Git-generated merge subjects ("Merge branch ...") are not conventional.
prepare_merge
expect reject 'merge with generated message' merge --no-ff --no-edit feat/side

# Control: the same merge succeeds with a conventional subject.
prepare_merge
expect accept 'merge with conventional message' \
    merge --no-ff -m 'chore: merge side' feat/side

# Concluding a pending merge with its generated message must also be refused.
prepare_merge
git -C "$repo" merge --quiet --no-ff --no-commit feat/side
expect reject 'commit of pending merge with generated message' commit --no-edit

# prepare_revert: HEAD is a commit that can be reverted.
prepare_revert() {
    prepare feat/valid-name
    printf 'content\n' >"$repo/file"
    git -C "$repo" add file
    fixture_commit 'feat: add file'
    enable_hooks
}

# Git-generated revert subjects ('Revert "..."') are not conventional, whichever
# way the revert is committed.
prepare_revert
expect reject 'revert --no-edit with generated message' revert --no-edit HEAD

prepare_revert
expect reject 'revert --edit with unchanged generated message' \
    revert --edit HEAD

prepare_revert
git -C "$repo" revert --no-commit HEAD
expect reject 'commit of pending revert with generated message' commit --no-edit

# Control: a revert succeeds with a conventional subject.
prepare_revert
git -C "$repo" revert --no-commit HEAD
expect accept 'revert with conventional message' commit -m 'revert: remove file'

# A custom comment character must not let a generated reference-style revert
# message through.
prepare_revert
git -C "$repo" config core.commentChar ';'
git -C "$repo" config revert.reference true
expect reject 'reference revert with core.commentChar=; and unchanged message' \
    revert --edit HEAD

# A revert of a historical revert generates a different subject.
prepare feat/valid-name
echo content >"$repo/file"
git -C "$repo" add file
fixture_commit 'Revert "feat: remove file"'
enable_hooks
expect reject 'reapply with generated message' revert --no-edit HEAD

for prefix in 'core.commentChar=#' 'core.commentChar=auto' 'core.commentChar=;' 'core.commentString=//'; do
    prepare_revert
    git -C "$repo" config "${prefix%%=*}" "${prefix#*=}"
    git -C "$repo" config revert.reference true
    expect reject "reference revert --no-edit with $prefix" revert --no-edit HEAD
done

printf '%d cases, %d failed\n' "$total" "$failed"
((failed == 0))
