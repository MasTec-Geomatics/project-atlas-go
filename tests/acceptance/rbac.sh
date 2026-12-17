#!/usr/bin/env bash

# Acceptance tests for per-route permissions observable in
# contracts/openapi.json. Reads only the published contract: no server,
# database or network is used.
#
# Every protected reference operation must declare exactly one permission in
# its x-atlas-permission string. Reads use view_reference and each action uses
# its own permission, so granting one permission enables only that action.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# Every failed expectation is collected, so one run reports all of them.
# -e also rejects an empty contract, which would otherwise produce no output.
jq -e -f /dev/stdin "$root/contracts/openapi.json" >/dev/null <<'JQ'
["get", "put", "post", "delete", "options", "head", "patch", "trace"] as $methods
| [.paths | to_entries[] | .key as $path | .value | to_entries[]
    | select(.key | IN($methods[]))
    | {id: "\(.key | ascii_upcase) \($path)", op: .value}] as $ops

# Exact permission per protected reference operation.
| {
    "GET /api/v1/admin/access": "manage_roles",
    "POST /api/v1/admin/access": "manage_roles",
    "GET /api/v1/reference/layers": "view_reference",
    "GET /api/v1/reference/loads": "view_reference",
    "POST /api/v1/reference/loads": "submit_loads",
    "POST /api/v1/reference/loads/{run_id}/cancel": "cancel_loads",
    "GET /api/v1/reference/sources": "view_reference",
    "POST /api/v1/reference/sources": "edit_sources",
    "GET /api/v1/reference/sources/checks": "view_reference",
    "POST /api/v1/reference/sources/checks": "check_sources",
    "PATCH /api/v1/reference/sources/{source_id}": "edit_sources",
    "POST /api/v1/reference/sources/check": "inspect_sources",
    "POST /api/v1/reference/sources/import": "import_sources"
  } as $matrix

# Anonymous static geography codes and health probes are not gated.
| ["GET /api/health", "GET /api/v1/reference/states"] as $public

| ["view_reference", "submit_loads", "cancel_loads", "inspect_sources",
   "check_sources", "import_sources", "edit_sources", "rollback_sources"] as $allowed

| [
    ($matrix | to_entries[] | . as $m
     | ($ops[] | select(.id == $m.key)) as $o
     | select($o.op["x-atlas-permission"] != $m.value)
     | "\($m.key): x-atlas-permission must be \($m.value | @json), got \($o.op["x-atlas-permission"] | @json)"),

    ($matrix | keys[] | . as $id
     | select(($ops | map(.id) | index($id)) == null)
     | "\($id): documented operation was removed"),

    # Any other protected operation must also name one known permission.
    ($ops[] | select((.id | IN($public[])) | not)
     | select($matrix[.id] == null)
     | select((.op["x-atlas-permission"] | type) != "string"
              or (.op["x-atlas-permission"] | IN($allowed[]) | not))
     | "\(.id): protected operation must declare a known x-atlas-permission string"),

    ($ops[] | select(.id | IN($public[]))
     | select(.op | has("x-atlas-permission"))
     | "\(.id): public exception must not declare x-atlas-permission")
  ]
| if . == [] then true else error("\n" + (map("FAIL: " + .) | join("\n"))) end
JQ
