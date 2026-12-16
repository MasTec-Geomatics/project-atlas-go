#!/usr/bin/env bash

# Acceptance test IAM-3-B03 (docs/iam-acceptance.md): the public API contract
# has no bootstrap path or operation, under any HTTP method.
# Reads only the published contract: no server, database or network is used.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

IFS= read -r -d '' program <<'JQ' || true
. as $root

# Local references only. Emits the item itself and every referenced Path Item,
# so sibling operations are kept. Cyclic or unresolved references are errors.
| def resolve($seen):
    .,
    (if type == "object" and has("$ref") and (.["$ref"] | startswith("#/")) then
        .["$ref"] as $ref
        | if $seen | index($ref) then error("cyclic $ref \($ref)") else . end
        | ($root | getpath($ref | ltrimstr("#/") | split("/")
            | map(gsub("~1"; "/") | gsub("~0"; "~")))) as $target
        | if $target == null then error("unresolved $ref \($ref)") else $target end
        | resolve($seen + [$ref])
    else empty end);

def bootstrap: ascii_downcase | test("boot[-_ ]?strap");

# Every HTTP method, standard or not, is an operation: any key of a path item
# whose value is an object, except the shared parameter list.
def operations:
    to_entries[]
    | select(.key != "parameters" and (.value | type) == "object");

def findings($section):
    ($root[$section] // {}) | to_entries[]
    | .key as $path
    | (if ($path | bootstrap) then "\($section) \($path): path names bootstrap" else empty end),
      (.value | resolve([]) | operations
        | .key as $method
        | .value as $op
        | ([$op.operationId?, $op.summary?, ($op.tags? // [])[]?, ($op | keys[] | select(startswith("x-")))]
           | map(select(type == "string" and bootstrap))
           | if length > 0 then "\($method | ascii_downcase) \($path): operation names bootstrap" else empty end));

[
    (if ($root.paths // {} | length) == 0 then "contract declares no paths" else empty end),
    findings("paths"),
    findings("webhooks")
]
| .[]
JQ

# Fixtures: name|path item|target operation|expected finding.
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
boot='{"post":{"operationId":"bootstrapEmployee"}}'
list='{"get":{"operationId":"listThings"}}'
ref="\"\$ref\":\"#/components/pathItems/t\""
fixture() {
    printf '{"paths":{"/a":%s},"components":{"pathItems":{"t":%s}}}' "$2" "$3" >"$tmp/$1.json"
    actual="$(jq -r "$program" "$tmp/$1.json")"
    if [[ "$actual" != "$4" ]]; then
        printf 'FAIL IAM-3-B03 self-check %s: got [%s]\n' "$1" "$actual" >&2
        exit 1
    fi
}
finding='post /a: operation names bootstrap'
fixture clean "{$ref}" "$list" ''
fixture inline "$boot" "$list" "$finding"
fixture sibling "${boot%\}},$ref}" "$list" "$finding"
fixture target "{$ref}" "$boot" "$finding"

report="$(jq -r "$program" "$root/contracts/openapi.json")"

if [[ -n "$report" ]]; then
    printf 'FAIL IAM-3-B03:\n%s\n' "$report" >&2
    exit 1
fi

printf 'IAM-3-B03: no bootstrap route in the public contract\n'
