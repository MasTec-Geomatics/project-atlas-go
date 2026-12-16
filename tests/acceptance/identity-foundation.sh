#!/usr/bin/env bash

# Acceptance test IAM-3-B03 (docs/iam-acceptance.md): the public API contract
# has no bootstrap path or operation, under any HTTP method.
# Reads only the published contract: no server, database or network is used.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

report="$(jq -r -f /dev/stdin "$root/contracts/openapi.json" <<'JQ'
. as $root

# Local references only. An unresolved target becomes null.
| def resolve:
    if type == "object" and has("$ref") and (.["$ref"] | startswith("#/")) then
        .["$ref"] as $ref
        | ($root | getpath($ref | ltrimstr("#/") | split("/")
            | map(gsub("~1"; "/") | gsub("~0"; "~")))) | resolve
    else . end;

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
      (.value | resolve | operations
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
)"

if [[ -n "$report" ]]; then
    printf 'FAIL IAM-3-B03:\n%s\n' "$report" >&2
    exit 1
fi

printf 'IAM-3-B03: no bootstrap route in the public contract\n'
