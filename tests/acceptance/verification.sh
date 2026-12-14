#!/usr/bin/env bash

# Acceptance tests for the Just gate interface in docs/quality-gates.md.
# Only lists and dry-runs recipes: no gate, network access or Docker is used.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
atlas=(just --justfile "$root/justfile" --working-directory "$root")
failed=0

fail() {
    echo "FAIL: $1" >&2
    failed=1
}

recipes=" $("${atlas[@]}" --summary) "
for recipe in format format-check lint test test-integration test-acceptance \
    build verify verify-api verify-web; do
    [[ "$recipes" == *" $recipe "* ]] || fail "missing public recipe: $recipe"
done

# Dry-run prints the commands of every dependency without running them.
plan="$("${atlas[@]}" --dry-run verify 2>&1)"

# require LABEL PATTERN: PATTERN must match a whole command in the plan, so
# that additions such as "|| true" do not satisfy a gate.
require() {
    grep -Eq -- "^$2\$" <<<"$plan" || fail "just verify omits or alters: $1"
}

require 'API generation' 'cd api && sfw go generate \./\.\.\.'
require 'API contract drift' 'git diff --exit-code HEAD -- api'
require 'API formatting' 'cd api && golangci-lint fmt --diff'
require 'API analysis' 'cd api && golangci-lint run \./\.\.\.'
require 'API unit tests' 'cd api && go test .*-skip .* \./\.\.\.'
require 'API integration tests' 'cd api && go test .*-run .* \./\.\.\.'
require 'API build' 'cd api && go build \./\.\.\.'
require 'API security' 'cd api && sfw go run golang\.org/x/vuln/cmd/govulncheck@[^ ]+ \./\.\.\.'

require 'web generation' 'cd web && bun run api:generate'
require 'web contract drift' 'git diff --exit-code HEAD -- web'
require 'web formatting' 'cd web && bun run fmt'
require 'web lint' 'cd web && bun run lint && bun run lint:css'
require 'web tests' 'cd web && bun run test --run'
require 'web build' 'cd web && bun run build'

# The dots stand for the quotes and the dollar sign in the printed command.
require 'independent acceptance' \
    'docker compose .* run .* -T acceptance bash -ec .test -f tests/acceptance/template\.sh; for suite in tests/acceptance/\*\.sh; do bash ".suite"; done.'

((failed == 0))
