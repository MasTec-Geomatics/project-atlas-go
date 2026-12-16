#!/usr/bin/env bash
# Verify the real runner first, then exercise host recipes with a Docker stub.
set -euo pipefail
[[ $PWD == /workspace && ! -w /workspace && ! -S /var/run/docker.sock ]]
[[ "$(ls /sys/class/net)" == lo ]]
grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status
grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status

# Detach disposable repositories from Git variables inherited from hooks.
git_vars="$(git rev-parse --local-env-vars)"
while read -r name; do unset "$name"; done <<<"$git_vars"
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export PATH="$work:$PATH" XDG_RUNTIME_DIR="$work" XDG_STATE_HOME="$work"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL="$work/gitconfig"
# Disposable host trust store. No developer keys enter this test container.
ssh-keygen -q -t ed25519 -N '' -f "$work/key"
echo "fixture $(cat "$work/key.pub")" >"$work/allowed"
git config --file "$work/gitconfig" gpg.format ssh
git config --file "$work/gitconfig" user.signingkey "$work/key"
git config --file "$work/gitconfig" gpg.ssh.allowedSignersFile "$work/allowed"
cat >"$work/docker" <<'STUB'
#!/usr/bin/env bash
set -eu
if [[ $1 == volume && $2 == ls ]]; then
    printf '%s\n' agentic-codex agentic-claude agentic-coderabbit
    exit 0
fi
if [[ $1 == run && "$*" == *"-dev:local id -u" ]]; then
    printf '%s\n' "${image_uid:-$DEV_UID}"
    exit 0
fi
if [[ $1 == run && "$*" == *"coderabbit auth login --no-browser" ]]; then
    [[ "$*" != *"--network host"* && "$*" == *"source=agentic-coderabbit,"* ]] || exit 1
    touch "$XDG_STATE_HOME/login"
    exit 0
fi
if [[ $1 == run ]]; then
    [[ "$*" == *"--pull never --network none --read-only"* && "$*" == *"-dev:local sh -ec"* ]] || exit 1
    [[ -z ${wrong_owner:-} || "$*" != *"src=agentic-$wrong_owner,"* ]]
    exit
fi
case " $* " in
    *" coderabbit usage --agent "*)
        printf '{"organization":"%s","includedReviews":{"state":"available","remaining":%s},"billingPeriod":{"usageBillingStatus":"%s"}}\n' "${org:-MasTec-Geomatics}" "${remaining:-1}" "${billing:-inactive}"
        exit 0 ;;
    *" login status "*|*" auth status "*) echo "$*" >> "$XDG_STATE_HOME/status"; exit 0 ;;
    *" acceptance just workflow-format-check workflow-lint "*) step=checks ;;
    *" acceptance bash tests/workflow.sh "*) step=workflow ;;
    *" acceptance bash "*tests/acceptance/*) step=suite ;;
    *" claude-test claude "*" --agent test-engineer "*) step=author ;;
    *) step= ;;
esac
if [[ -n $step ]]; then
    echo "$step" >> "$XDG_STATE_HOME/steps"
    if [[ $step == "${fail_step:-}" ]]; then exit 42; fi
    exit 0
fi
touch "$XDG_STATE_HOME/launched"
case "$*" in
    *"claude-review claude "*)
        cat > "$XDG_STATE_HOME/diff"
        echo APPROVED
        exit 0 ;;
    *"coderabbit review "*)
        echo "$*" > "$XDG_STATE_HOME/rabbit"
        exit 0 ;;
esac
# Mirror the implementation container's Git mount in this Docker stub.
if [[ ${CODEX_ACCESS:-} == rw ]]; then
    host="$OLDPWD"
    test "$PWD" != "$host"
    test ! -e ignored.txt
    export GIT_AUTHOR_NAME=Test GIT_COMMITTER_NAME=Test
    export GIT_AUTHOR_EMAIL=test@example.invalid GIT_COMMITTER_EMAIL=test@example.invalid
fi
case "$scenario" in
    unstaged) echo changed >> AGENTS.md ;;
    assume-unchanged|skip-worktree)
        git update-index "--$scenario" AGENTS.md
        echo changed >> AGENTS.md
        test -z "$(git status --porcelain)" ;;
    adr) echo changed >> docs/adr/0027-agent-development.md; git add docs/adr ;;
    staged-attributes|committed-attributes)
        mkdir src
        echo 'app.go -diff' >src/.gitattributes
        git add src/.gitattributes
        if [[ $scenario == committed-attributes ]]; then
            git commit --quiet -m 'chore: change nested diff policy'
        fi ;;
    workflow)
        echo changed >> .github/workflows/verify.yml
        git commit --quiet -am 'ci: simulate workflow edit' ;;
    hidden-adr|hidden-workflow)
        if [[ $scenario == hidden-adr ]]; then
            policy=docs/adr/0027-agent-development.md
        else
            policy=.github/workflows/verify.yml
        fi
        git update-index --assume-unchanged "$policy"
        echo changed >> "$policy"
        test -z "$(git status --porcelain)" ;;
    origin-created|origin-moved)
        tip="$(git -C "$host" commit-tree HEAD^{tree} -p HEAD -m "test: simulate fetch")"
        git -C "$host" update-ref refs/remotes/origin/main "$tip" ;;
    divergent) git update-ref HEAD "$(git commit-tree HEAD^{tree} -m 'test: unrelated history')" ;;
    folded) git fetch --quiet --no-tags "$host/.git" refs/heads/test/imported; git merge --quiet --ff-only FETCH_HEAD ;;
    nested) env -u GIT_DIR -u GIT_WORK_TREE git init -q child ;;
    gitlink|staged-link)
        git update-index --add --cacheinfo "160000,$(git rev-parse HEAD),child"
        if [[ $scenario == gitlink ]]; then git commit -qm 'test: add a gitlink'; fi ;;
    redirected) printf '.\n' > "${GIT_DIR:-.git}/commondir" ;;
    replaced)
        # Simulate an interrupted run that left a different Git directory
        # with the same refs, branch and config but no in-checkout marker.
        mv "$host/.git" "$XDG_STATE_HOME/original-git"
        mv "$XDG_STATE_HOME/copied-git" "$host/.git"
        exit 42 ;;
    unsigned|success|interrupted|concurrent|collision|unfinished)
        git update-ref -d refs/heads/test/unrelated
        git update-ref -d refs/stash
        git tag task-only
        if [[ $scenario == concurrent ]]; then echo operator >"$host/notes.txt"; fi
        if [[ $scenario == collision ]]; then echo change >ignored.txt; git add ignored.txt; fi
        if [[ $scenario == unfinished ]]; then echo unfinished >notes.txt; fi
        if [[ $scenario == interrupted ]]; then
            echo change > implementation.txt
            git add implementation.txt
        fi
        if [[ $scenario == unsigned ]]; then git commit --quiet --allow-empty --no-gpg-sign -m 'test: unsigned parent'; fi
        git commit -S --quiet --allow-empty -m 'test(workflow): simulate implementation' -m 'A separate body.'
        if [[ $scenario == interrupted ]]; then exit 42; fi ;;
esac
STUB
chmod +x "$work/docker"
# Never call an installed Greptile CLI or a review provider from a fixture.
cat >"$work/greptile" <<'STUB'
#!/bin/sh
touch "$XDG_STATE_HOME/launched"
echo "$*" > "$XDG_STATE_HOME/greptile-args"
STUB
chmod +x "$work/greptile"

reject() {
    if just "$@" >"$work/log" 2>&1; then
        echo "Unexpected success for $scenario running just $*" >&2
        exit 1
    fi
}

# A later valid file must not mask an invalid configuration.
(
    cd "$work"
    mkdir .devcontainer .claude .greptile
    echo '{}' >.devcontainer/devcontainer.json
    echo '{}' >.greptile/config.json
    echo '{}' >.greptile/files.json
    for invalid in '' 'false' '[]' '{} {}'; do
        echo "$invalid" >.claude/settings.json
        scenario=json reject --justfile "$root/justfile" --working-directory "$work" workflow-lint
        grep -q 'Expected one JSON object in .claude/settings.json' "$work/log"
    done
)

export scenario
for scenario in success unsigned unstaged assume-unchanged skip-worktree adr workflow hidden-adr hidden-workflow \
    staged-attributes committed-attributes origin-created origin-moved folded divergent nested gitlink staged-link \
    redirected replaced concurrent collision unfinished interrupted; do
    git init --quiet --initial-branch=test/workflow-fixture "$work/$scenario"
    cd "$work/$scenario"
    cp -R "$root"/{justfile,.githooks,.github,docs,AGENTS.md} .
    mkdir -p scripts deploy
    cp -R "$root/scripts/release" scripts/
    cp -R "$root/deploy/production" deploy/
    git config user.name Test
    git config user.email test@example.invalid
    if [[ $scenario != folded ]]; then git config core.hooksPath .githooks; fi
    echo original >notes.txt
    git add .
    git commit --quiet -m 'test: prepare guard fixture'
    case "$scenario" in
        folded)
            # Simulate importing historical commits created before hooks were installed.
            git switch -qc test/imported
            git commit --quiet --allow-empty -m $'feat:\nmissing first-line description'
            git switch -q test/workflow-fixture
            git config core.hooksPath .githooks
            ;;
        unsigned | success | interrupted)
            git branch test/unrelated
            echo "private work" >local.txt
            git add local.txt
            git stash push -q
            stash="$(git rev-parse refs/stash)"
            ;;
        origin-moved) git update-ref refs/remotes/origin/main HEAD ;;
        replaced) cp -R .git "$work/copied-git" ;;
    esac
    baseline="$(just --evaluate CODEX_BASELINE)"
    echo ignored.txt >>.git/info/exclude
    echo private >ignored.txt
    start="$(git rev-parse HEAD)"
    rm -f "$work/launched"
    if [[ $scenario == success ]]; then
        echo staged >pending
        git add pending
        reject implement fixture
        test ! -e "$work/launched"
        test "$(git show :pending)" = staged
        git restore --staged pending
        reject implement fixture # Untracked work is not part of the task revision.
        test ! -e "$work/launched"
        rm pending

        echo operator >notes.txt
        reject implement fixture
        test ! -e "$work/launched"
        : >"$work/steps"
        reject accept fixture
        test ! -s "$work/steps"
        test "$(cat notes.txt)" = operator
        git add notes.txt
        git restore --source=HEAD --worktree notes.txt
        reject implement fixture # Worktree matches HEAD but the index differs.
        test ! -e "$work/launched"
        test "$(git show :notes.txt)" = operator
        git restore --staged notes.txt
        rm notes.txt
        reject implement fixture
        test ! -e "$work/launched"
        test ! -e "$baseline"
        git restore notes.txt
        just implement fixture
    else
        reject implement fixture
        test -s "$baseline"
        case "$scenario" in
            assume-unchanged | skip-worktree) grep -q 'Hidden index entries' "$work/log" ;;
            hidden-* | origin-* | gitlink | staged-link) grep -q 'Review base or policy changed' "$work/log" ;;
            *-attributes) grep -Fq "src/.gitattributes" "$work/log" ;;
            unsigned)
                grep -q 'Unverified task commit' "$work/log"
                test "$(git rev-parse HEAD)" = "$start"
                draft="$(git -C "$(dirname "$baseline")/$(sed -n '5p' "$baseline")" rev-parse HEAD)"
                git rebase --force-rebase --gpg-sign "$start" "$draft"
                signed="$(git rev-parse HEAD)"
                git switch -q test/workflow-fixture
                reject recover '' "$start"
                just recover '' "$signed"
                test "$(git rev-parse HEAD)" = "$signed"
                test ! -e "$baseline"
                ;;
            folded) grep -q "Invalid commit message" "$work/log" ;;
            nested) grep -q "Nested Git" "$work/log" ;;
            redirected)
                grep -q 'Unexpected Git common directory' "$work/log"
                task="$(dirname "$baseline")/$(sed -n '5p' "$baseline")"
                # Manual inspection must stop before reading redirected Git settings.
                reject --justfile "$PWD/justfile" --working-directory "$task" _check-memory
                grep -q 'Unexpected Git common directory' "$work/log"
                ;;
        esac
    fi
    if [[ $scenario == folded || $scenario == committed-attributes || $scenario == divergent ]]; then
        git clone -q --no-local --single-branch . "$work/trusted-$scenario"
        (
            cd "$work/trusted-$scenario"
            reject recover "$baseline"
            test "$(git rev-parse HEAD)" = "$start"
            test -s "$baseline"
        )
    fi
    test "$(cat ignored.txt)" = private
    if [[ $scenario == concurrent || $scenario == collision || $scenario == unfinished ]]; then
        test "$(git rev-parse HEAD)" = "$start"
        reject recover
        if [[ $scenario == concurrent ]]; then test "$(cat notes.txt)" = operator; fi
        if [[ $scenario == unfinished ]]; then test "$(cat notes.txt)" = original; fi
    fi
    test -f "$work/launched" || {
        cat "$work/log" >&2
        exit 1
    }
    if [[ $scenario == success || $scenario == interrupted ]]; then
        test "$(git rev-parse refs/heads/test/unrelated)" = "$start"
        test "$(git rev-parse refs/stash)" = "$stash"
        test "$(git show "$stash:local.txt")" = "private work"
        if git show-ref --verify --quiet refs/tags/task-only; then exit 1; fi
    fi
    if [[ $scenario == interrupted || $scenario == replaced ]]; then
        rm "$work/launched"
        if [[ $scenario == interrupted ]]; then
            cd "$work"
            mv interrupted moved
            cd moved
            test "$(just --evaluate CODEX_BASELINE)" = "$baseline"
        fi
        scenario=success reject implement fixture
        reject verify
        grep -q "just recover" "$work/log"
        for reviewer in review rabbit greptile; do
            reject "$reviewer" "$start"
            grep -q "just recover" "$work/log"
        done
        test ! -e "$work/launched"
        if [[ $scenario == replaced ]]; then
            reject recover
            grep -q "Checkout identity changed" "$work/log"
            reject recover "$baseline"
            test -s "$baseline"
        else
            test "$(git rev-parse HEAD)" = "$start"
            # A trusted clone must reproduce the recorded base and policy.
            git clone -q --no-local --single-branch . "$work/trusted"
            (
                cd "$work/trusted"
                git branch main HEAD
                reject recover "$baseline"
                grep -q "Review base or policy changed" "$work/log"
                git branch -d main
                echo changed >>docs/adr/0027-agent-development.md
                reject recover "$baseline"
                grep -q "Review base or policy changed" "$work/log"
                git restore docs/adr
                just recover "$baseline"
                test "$(git show HEAD:implementation.txt)" = change
                test -s "$baseline"
                test -d "$(dirname "$baseline")/$(sed -n '5p' "$baseline")/.git"
            )
            test "$(git rev-parse HEAD)" = "$start"
            just recover
            test "$(git show HEAD:implementation.txt)" = change
            git diff --cached --quiet
            test "$(git rev-parse refs/stash)" = "$stash"
            scenario=success
            just implement fixture
        fi
    fi
done

# A shallow host may have boundaries unrelated to the task branch.
git branch test/other HEAD~1
git clone -q --depth 1 --no-single-branch "file://$PWD" "$work/shallow"
(
    cd "$work/shallow"
    git config user.name Test
    git config user.email test@example.invalid
    git config core.hooksPath .githooks
    test "$(wc -l <.git/shallow)" -gt 1
    scenario=interrupted reject implement fixture
    baseline="$(just --evaluate CODEX_BASELINE)"
    store="$(dirname "$baseline")/$(sed -n '5p' "$baseline")/.git"
    test "$(wc -l <"$store/shallow")" -eq 1
    for boundary in .git/shallow "$store/shallow"; do
        mv "$boundary" "$work/saved"
        reject recover
        mv "$work/saved" "$boundary"
    done
    just recover
    test ! -e "$baseline"
)

# Reviews require a canonical base or an immutable commit ID.
base="$(git rev-parse HEAD~1)"
git branch release HEAD
# Both reviewers must see the committed change, even with lookalike refs.
review_blocked() {
    rm -f "$work/launched"
    reject review "$1"
    reject rabbit "$1"
    reject greptile "$1"
    test ! -e "$work/launched"
}
review_blocked "$base" # Different commits, identical trees.
review_blocked "$(git rev-parse HEAD)"
echo implementation >app.txt
git add app.txt
git commit --quiet -m 'feat: implement the change'
for ref in release refs/heads/release HEAD HEAD~1; do
    reject _base "$ref"
done

review_blocked release
# A tag matching the qualified ref name must never stand in for a missing ref.
git update-ref refs/tags/refs/heads/main "$base"
git update-ref refs/tags/refs/remotes/origin/main "$base"
reject _base main
reject _base origin/main
git branch main "$base"
git update-ref refs/remotes/origin/main "$base"
for ref in main origin/main "$base"; do
    test "$(just _base "$ref")" = "$base"
done
just review main >/dev/null
test -d web/node_modules
grep -q '^+implementation' "$work/diff"
just greptile main
grep -Fxq "review --agent -b $base" "$work/greptile-args"
org=other reject rabbit origin/main
remaining=0 reject rabbit origin/main
billing=active reject rabbit origin/main
test ! -e "$work/rabbit"
just rabbit origin/main
grep -Fq -- "--base-commit=$base" "$work/rabbit"
grep -Fq -- '--committed' "$work/rabbit"
# Bun dependencies contain their own reviewer instructions and Git attributes.
mkdir -p web/node_modules/pkg
echo 'web/node_modules/' >>.git/info/exclude
touch web/node_modules/pkg/{CLAUDE.md,.gitattributes}
just _clean-checkout
git add -f web/node_modules/pkg/CLAUDE.md
reject _check-memory
git restore --staged web/node_modules/pkg/CLAUDE.md
mv web/node_modules "$work/modules"
ln -s "$work/modules" web/node_modules
reject _check-memory
rm web/node_modules
rm app.txt
review_blocked main
git restore app.txt
git update-index --assume-unchanged app.txt
review_blocked main
git update-index --no-assume-unchanged app.txt
touch extra.txt
review_blocked main
rm extra.txt
mkdir -p tests/acceptance
echo 'tests/acceptance/local.sh' >>.git/info/exclude
touch tests/acceptance/local.sh
reject _clean-protected
review_blocked main
reject test-acceptance
grep -q 'Ignored acceptance' "$work/log"
rm tests/acceptance/local.sh

# Ignore rules must not expose local configuration to a reviewer or author.
mkdir -p nested
printf "%s\n" ".env" ".env.*" >>.git/info/exclude
for file in .env .env.local nested/.env nested/.env.development; do
    touch "$file"
    review_blocked main
    reject accept fixture
    reject auth-status
    grep -q "environment files" "$work/log"
    rm "$file"
done
just _clean-checkout

# An ignored tree can contain a nested Git checkout that git ls-files skips.
mkdir -p .worktrees/task
echo '.worktrees/' >>.git/info/exclude
for file in CLAUDE.md .mcp.json .claude/settings.local.json .greptile/config.json; do
    mkdir -p ".worktrees/task/$(dirname "$file")"
    touch ".worktrees/task/$file"
    reject _check-memory
    grep -q "Cannot verify reviewer instructions" "$work/log"
    rm ".worktrees/task/$file"
done
rmdir .worktrees/task/.claude .worktrees/task/.greptile
git init -q .worktrees/task
reject _check-memory
grep -q "Nested Git checkout" "$work/log"
mv .worktrees/task scratch
touch scratch/CLAUDE.md
reject _check-memory
rm scratch/CLAUDE.md
reject _check-memory
mv scratch/.git "$work/nested-repo"
echo 'gitdir: ../.git' >scratch/.git
reject _check-memory
rm scratch/.git
mkdir -p component/.claude
touch .mcp.json component/CLAUDE.md component/.claude/settings.json
git add .mcp.json component
review_blocked main
git commit --quiet -m 'test: include approved reviewer settings'
just _check-memory

# A private volume blocks its own provider, without blocking other logins.
reject check-volumes unknown
for provider in codex claude coderabbit; do
    export wrong_owner="$provider"
    reject check-volumes
    reject "login-$provider"
    : >"$work/status"
    reject auth-status
    test "$(wc -l <"$work/status")" -eq 2
    if grep -q "$provider" "$work/status"; then exit 1; fi
    unset wrong_owner
    # Recheck image identity even after migrating the provider files.
    image_uid="$(($(id -u) + 1))" reject "login-$provider"
    grep -q 'just build-dev' "$work/log"
done
test ! -e "$work/launched"
test ! -e "$work/login"
just login-coderabbit
test -f "$work/login"

# Exercise each public test entry point and every failure in its call order.
mkdir -p tests/acceptance
for script in tests/workflow.sh tests/acceptance/template.sh; do
    printf 'touch %q\n' "$work/host-run" >"$script"
done
git add tests
git commit -qm 'test: prepare offline suite'
check_steps() {
    local expected="$1" before="" step
    shift
    : >"$work/steps"
    just "$@"
    test "$(paste -sd ' ' "$work/steps")" = "$expected"
    for step in $expected; do
        : >"$work/steps"
        fail_step="$step" reject "$@"
        before="${before:+$before }$step"
        test "$(paste -sd ' ' "$work/steps")" = "$before"
    done
    test ! -e "$work/host-run"
}
check_steps workflow workflow-test
check_steps suite test-acceptance
check_steps 'author suite' accept fixture
check_steps 'checks workflow suite' verify-workflow
