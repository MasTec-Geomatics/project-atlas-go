#!/usr/bin/env bash

# Acceptance tests for the authentication requirements observable in contracts/openapi.json.
# Reads only the published contract: no server, database or network is used.
#
# Covered: the protected reference surface, the two public exceptions, bearer
# credential semantics with no anonymous alternative, and distinct 401, 403 and
# 503 outcomes. Operations that the contract does not document are not assumed:
# any other operation must simply be protected.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# Every failed expectation is collected, so one run reports all of them.
# -e also rejects an empty contract, which would otherwise produce no output.
jq -e -f /dev/stdin "$root/contracts/openapi.json" >/dev/null <<'JQ'
. as $root

| ["get", "put", "post", "delete", "options", "head", "patch", "trace"] as $methods
| [.paths | to_entries[] | .key as $path | .value | to_entries[]
    | select(.key | IN($methods[]))
    | {id: "\(.key | ascii_upcase) \($path)", op: .value}] as $ops

# The only operations allowed to be anonymous.
| ["GET /api/health", "GET /api/v1/reference/states"] as $public

# Operations that must stay published and protected. A removal is a failure.
| ["GET /api/v1/admin/access", "POST /api/v1/admin/access", "GET /api/v1/reference/layers",
   "GET /api/v1/reference/loads",
   "POST /api/v1/reference/loads",
   "POST /api/v1/reference/loads/{run_id}/cancel",
   "GET /api/v1/reference/sources",
   "POST /api/v1/reference/sources",
   "GET /api/v1/reference/sources/checks",
   "POST /api/v1/reference/sources/checks",
   "PATCH /api/v1/reference/sources/{source_id}",
   "POST /api/v1/reference/sources/check",
   "POST /api/v1/reference/sources/import"] as $protected

# An operation's own requirements replace the document-level ones.
| def security($op):
    if $op | has("security") then $op.security else $root.security end;

# Anonymous when nothing is required, or any alternative needs no credential.
def anonymous($s):
    $s == null or ($s | type) != "array" or ($s | length) == 0
    or any($s[]; type != "object" or length == 0);

# Every named scheme is an HTTP bearer credential: never a query, cookie or
# custom header secret. The scheme's name is irrelevant.
def bearer($s):
    [$s[] | keys[]] as $names
    | ($names | length) > 0
      and all($names[]; . as $n
          | $root.components.securitySchemes[$n]
          | . != null and .type == "http" and (.scheme | ascii_downcase) == "bearer");

def is_public: .id | IN($public[]);

[
    (($protected + $public)[] as $id
     | select(($ops | map(.id) | index($id)) == null)
     | "\($id): documented operation was removed"),

    ($ops[] | select(is_public | not)
     | select(anonymous(security(.op)))
     | "\(.id): must require a credential, with no anonymous alternative"),

    ($ops[] | select(is_public | not)
     | select(anonymous(security(.op)) | not)
     | select(bearer(security(.op)) | not)
     | "\(.id): must require an HTTP bearer credential"),

    ($ops[] | select(is_public | not) | . as $o
     | ["401", "403", "503"][]
     | select($o.op.responses[.] == null)
     | "\($o.id): must declare a \(.) response"),

    # Missing credentials, denied permission and unavailable policy differ.
    ($ops[] | select(is_public | not)
     | [.op.responses["401", "403", "503"].description?] as $d
     | select(($d | length) != 3 or any($d[]; type != "string" or . == "") or ($d | unique | length) != 3)
     | "\(.id): 401, 403 and 503 must have distinct, nonempty descriptions"),

    ($ops[] | select(is_public)
     | select(anonymous(security(.op)) | not)
     | "\(.id): public exception must not claim a credential"),

    ($ops[] | select(is_public)
     | select(.op.responses | has("401") or has("403"))
     | "\(.id): public exception must not declare an authentication or permission error")
  ]
| if . == [] then true else error("\n" + (map("FAIL: " + .) | join("\n"))) end
JQ
