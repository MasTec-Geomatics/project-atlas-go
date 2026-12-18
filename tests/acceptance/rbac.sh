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

# The jq programs below need jq 1.6 or newer.
jq_version="$(jq --version)" || {
    echo "FAIL: jq is required" >&2; exit 1
}
jq_version="${jq_version#jq-}"
jq_major="${jq_version%%.*}"
jq_rest="${jq_version#*.}"
jq_minor="${jq_rest%%[!0-9]*}"
if ! [[ "$jq_major" =~ ^[0-9]+$ ]] || ! ((jq_major > 1 || (jq_major == 1 && ${jq_minor:-0} >= 6))); then
    echo "FAIL: jq >= 1.6 is required, found jq-$jq_version" >&2
    exit 1
fi

# Every failed expectation is collected, so one run reports all of them.
# -e also rejects an empty contract, which would otherwise produce no output.
jq -e -f /dev/stdin "$root/contracts/openapi.json" >/dev/null <<'JQ'
. as $root

# Resolve a local "#/..." reference, following chains. Anything else yields null.
| def deref($n):
    if $n > 8 then null
    elif type == "object" and has("$ref") then
        (.["$ref"]) as $r
        | if ($r | type) == "string" and ($r | startswith("#/")) then
            ($r | ltrimstr("#/") | split("/") | map(gsub("~1"; "/") | gsub("~0"; "~"))) as $p
            | ($root | getpath($p)) | deref($n + 1)
          else null end
    else . end;
def deref: deref(0);

# Decimal string identifiers and versions, never JSON numbers.
def decimal: type == "object" and .type == "string" and .pattern == "^[1-9][0-9]{0,18}$";

["get", "put", "post", "delete", "options", "head", "patch", "trace"] as $methods
| [.paths | to_entries[] | .key as $path | .value
    | if has("$ref") and length != 1 then error("mixed path reference at \($path)") else deref end
    | if type != "object" then error("unresolved path at \($path)") else to_entries[] end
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

# Access administration contract.
| ($ops | map(select(.id == "POST /api/v1/admin/access").op)[0] // {}) as $post
| ($ops | map(select(.id == "GET /api/v1/admin/access").op)[0] // {}) as $get
| ($post.requestBody.content["application/json"].schema | deref // {}) as $change
| ($get.responses["200"] | deref | .content["application/json"].schema | deref // {}) as $admin
| ($admin.properties.users.items | deref // {}) as $user
| ($admin.properties.roles.items | deref // {}) as $role
| ($user.properties.assignments.items | deref // {}) as $assign
| ["create_user", "activate", "deactivate", "assign", "revoke", "create_role", "edit_role"] as $actions

# Anonymous static geography codes and health probes are not gated.
| ["GET /api/health", "GET /api/v1/reference/states"] as $public

| ["view_reference", "submit_loads", "cancel_loads", "inspect_sources",
   "check_sources", "import_sources", "edit_sources", "rollback_sources"] as $allowed

| [
    (if (.openapi | type) == "string" and (.openapi | test("^3\\.1\\.[0-9]+$")) then empty
     else "openapi must be 3.1.x, got \(.openapi | @json)" end),

    (.paths | keys[] | select(startswith("/api/v1/iam/") or . == "/api/v1/iam")
     | "\(.): IAM routes must not be published"),

    ($ops[] | select(.id | IN("GET /api/v1/admin/access", "POST /api/v1/admin/access"))
     | select((.op["x-atlas-permission"] != "manage_roles") or (.op.security | type) != "array"
              or (.op.security | length) == 0 or any(.op.security[]; length == 0))
     | "\(.id): must be non-public and require manage_roles"),

    (select(($change.required // []) | index("action") == null)
     | "POST /api/v1/admin/access: action must be required"),

    (select((($change.properties.action.enum // []) | sort) != ($actions | sort))
     | "POST /api/v1/admin/access: supported actions must be \($actions | @json)"),

    (("user_id", "role_id", "version") as $k
     | select(($change.properties[$k] | deref | decimal) | not)
     | "AccessChange.\($k): must be a decimal string"),

    (select(($change.properties.assignment_id | deref | .type) != "string")
     | "AccessChange.assignment_id: must be a string property for revoke"),

    (select(($post.description | type) != "string"
            or ($post.description | test("[Rr]evoke[^.]*assignment_id") | not))
     | "POST /api/v1/admin/access: description must state that revoke requires assignment_id"),

    ({"AccessUser": $user, "AccessRole": $role}
     | to_entries[] | . as $e | ("id", "version") as $k
     | select(($e.value.properties[$k] | deref | decimal) | not)
     | "\($e.key).\($k): must be a decimal string"),

    (select(($assign.properties.role_id | deref | decimal) | not)
     | "AccessAssignment.role_id: must be a decimal string"),

    (select(($assign.required // []) | index("assignment_id") == null)
     | "AccessAssignment.assignment_id: must be present for revoke"),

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
