#!/usr/bin/env bash

# Acceptance tests for the IAM invariants observable in contracts/openapi.json.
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
| ["GET /api/v1/reference/layers",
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

# Responses may be inline or local $ref components.
def deref:
    if type == "object" and has("$ref") then
        (.["$ref"]) as $r
        | if ($r | startswith("#/")) then
            ($r | ltrimstr("#/") | split("/") | map(gsub("~1"; "/") | gsub("~0"; "~"))) as $p
            | ($root | getpath($p) | deref)
          else null end
    else . end;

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
     | [.op.responses["401", "403", "503"] | deref | .description?] as $d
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

# Phase 5 (IAM-5-G01, IAM-5-D04 and the safe audit contract of ADR 0028):
# the administration API under /api/v1/iam. Schemas, parameters and responses
# may be inline or local $ref components. Nothing here proves runtime behavior.
jq -e -f /dev/stdin "$root/contracts/openapi.json" >/dev/null <<'JQ'
. as $root

| def deref:
    if type == "object" and has("$ref") then
        (.["$ref"]) as $r
        | if ($r | startswith("#/")) then
            ($r | ltrimstr("#/") | split("/") | map(gsub("~1"; "/") | gsub("~0"; "~"))) as $p
            | ($root | getpath($p) | deref)
          else null end
    else . end;

# Every schema reachable from a schema, following refs once per path.
def nodes($seen):
    if type != "object" then empty
    elif has("$ref") then
        (.["$ref"]) as $r
        | if ($seen | index($r)) then empty else (deref | nodes($seen + [$r])) end
    else ., ((
        (.properties | objects | .[]), (.items | objects),
        ((.allOf, .oneOf, .anyOf) | arrays | .[]),
        (.then | objects), (.else | objects), (.additionalProperties | objects)
    ) | nodes($seen))
    end;

# A schema together with the schemas it merges through allOf.
def flat($seen):
    if type != "object" then empty
    elif has("$ref") then
        (.["$ref"]) as $r
        | if ($seen | index($r)) then empty else (deref | flat($seen + [$r])) end
    else ., ((.allOf | arrays | .[]) | flat($seen))
    end;

def actions: [flat([]) | .properties.action? | select(type == "object") | deref];
def pinned($v): [actions[] | select(.const == $v or .enum == [$v])] | length > 0;
def requires($n): [flat([]) | .required? // [] | .[]] | index($n) != null;

["get", "put", "post", "delete", "options", "head", "patch", "trace"] as $methods
| [.paths | to_entries[] | .key as $path | .value as $item | $item | to_entries[]
    | select(.key | IN($methods[]))
    | {id: "\(.key | ascii_upcase) \($path)", path: $path, op: .value,
       params: ((($item.parameters // []) + (.value.parameters // [])) | map(deref))}] as $ops
| [$ops[] | select(.path | startswith("/api/v1/iam"))] as $iam

| ["GET /api/v1/iam/employees",
   "GET /api/v1/iam/roles",
   "GET /api/v1/iam/permissions",
   "GET /api/v1/iam/audit",
   "GET /api/v1/iam/employees/{id}/access",
   "POST /api/v1/iam/employees",
   "POST /api/v1/iam/roles",
   "POST /api/v1/iam/enrollments/prove"] as $expected
| [$iam[] | select(.id | startswith("POST "))] as $cmds
| [$iam[] | select(.id == "GET /api/v1/iam/audit")] as $audit
| [$iam[] | select(.id == "GET /api/v1/iam/employees/{id}/access")] as $access

# Names that must never be part of an IAM response.
| "password|passwd|secret|verifier|credential|authorization|cookie|api_?key|canary|stack|sql|(^|[_-])raw([_-]|$)|token|invit[a-z]*[_-]?(url|link)|setup_?authorization" as $unsafe

| def security($op): if $op | has("security") then $op.security else $root.security end;
def anonymous($s):
    $s == null or ($s | type) != "array" or ($s | length) == 0
    or any($s[]; type != "object" or length == 0);
def bearer($s):
    [$s[] | keys[]] as $names
    | ($names | length) > 0
      and all($names[]; . as $n
          | $root.components.securitySchemes[$n] | deref
          | . != null and .type == "http" and (.scheme | ascii_downcase) == "bearer");
def body: .op.requestBody | deref | .content["application/json"].schema?;
def bodynodes: [body | nodes([])];
def success: [.op.responses | to_entries[] | select(.key | test("^2[0-9][0-9]$"))
    | .value | deref | .content["application/json"].schema? | select(. != null)];
def revoke_enum: [bodynodes[] | actions[] | select(((.enum // []) | index("revoke") != null) or .const == "revoke")] | length > 0;
def variants: [bodynodes[] | select(pinned("revoke"))];
def conditionals: [bodynodes[] | select(has("if") and (.if | pinned("revoke")))];
def variant_ok: requires("assignment_id")
    and ([flat([]) | .properties.assignment_id? | select(. != null)] | length > 0);
def conditional_ok: [.then | flat([]) | .required? // [] | .[]] | index("assignment_id") != null;

[
    # The approved surface is exact, with no bootstrap route anywhere.
    ($expected[] | select(. as $e | ($iam | map(.id) | index($e)) == null)
     | "\(.): required IAM operation is not published"),
    ($iam[] | select(.id | IN($expected[]) | not)
     | "\(.id): operation is outside the approved IAM contract"),
    ($ops[] | select(.path | test("bootstrap"; "i"))
     | "\(.id): no bootstrap route may be published (IAM-3-B03)"),

    # IAM-5-G01: bearer credentials, and distinct 401, 403 and 503.
    ($iam[] | select(anonymous(security(.op)))
     | "\(.id): must require a credential, with no anonymous alternative"),
    ($iam[] | select(anonymous(security(.op)) | not) | select(bearer(security(.op)) | not)
     | "\(.id): must require an HTTP bearer credential"),
    ($iam[] | . as $o | ["401", "403", "503"][] | select($o.op.responses[.] == null)
     | "\($o.id): must declare a \(.) response"),
    ($iam[] | [.op.responses["401", "403", "503"] | deref | .description?] as $d
     | select(($d | length) != 3 or any($d[]; type != "string" or . == "") or ($d | unique | length) != 3)
     | "\(.id): 401, 403 and 503 must have distinct, nonempty descriptions"),

    # Commands: required JSON body with a bounded action, and an idempotency key.
    ($cmds[] | select(.op.requestBody | deref | .required != true)
     | "\(.id): request body must be required"),
    ($cmds[] | select(body == null)
     | "\(.id): must define an application/json request body"),
    ($cmds[] | select(body != null)
     | select([.params[] | select(.in == "header" and (.name | ascii_downcase) == "idempotency-key"
                                  and .required == true
                                  and ((.schema | deref | .type?) // "string") == "string")] | length != 1)
     | "\(.id): must require exactly one string Idempotency-Key header parameter"),
    ($cmds[] | select(body != null)
     | select([bodynodes[] | select(requires("action"))] | length == 0)
     | "\(.id): request body must require an action"),
    ($cmds[] | select(body != null)
     | select([bodynodes[] | actions[] | select(((.enum // []) | length) > 0 or has("const"))] | length == 0)
     | "\(.id): action must be a bounded enum or const"),
    ($iam[] | select(.id | startswith("GET "))
     | select([.params[] | select(.in == "header" and (.name | ascii_downcase) == "idempotency-key")] | length > 0)
     | "\(.id): a read must not take an Idempotency-Key"),

    # IAM-5-D04: revoke names the assignment instance.
    (if ($cmds | length) > 0 and ([$cmds[] | revoke_enum] | any | not)
     then "no IAM command defines a revoke action" else empty end),
    ($cmds[] | select(body != null) | select(revoke_enum)
     | select((variants | length) + (conditionals | length) == 0)
     | "\(.id): revoke must be pinned to a variant or condition that requires assignment_id"),
    ($cmds[] | select(body != null) | variants[] | select(variant_ok | not)
     | "revoke variant must require and define assignment_id"),
    ($cmds[] | select(body != null) | conditionals[] | select(conditional_ok | not)
     | "conditional revoke must require assignment_id"),
    # A client reads the assignment instance before it can revoke it.
    ($access[] | select([success[] | nodes([]) | .properties.assignment_id? | select(. != null)] | length == 0)
     | "\(.id): response must expose each assignment_id"),
    ($access[] | select([.params[] | select(.in == "path" and .name == "id" and .required == true)] | length != 1)
     | "\(.id): must require the id path parameter"),

    # Safe audit: closed, allowlisted fields and no secret-bearing names.
    ($audit[] | select(success | length == 0)
     | "\(.id): must define a JSON success response"),
    ($audit[] | success[] | nodes([])
     | select(.type == "object" or has("properties") or has("additionalProperties"))
     | select(.additionalProperties != false)
     | "GET /api/v1/iam/audit: every response object must set additionalProperties false (allowlist)"),
    ($audit[] | success[] | nodes([])
     | select(.type == "object" and (has("properties") | not) and (has("allOf") | not))
     | "GET /api/v1/iam/audit: free-form objects are not an allowlist"),
    ($iam[] | . as $o | success[] | nodes([]) | (.properties? // {}) | keys[]
     | select(test($unsafe; "i"))
     | "\($o.id): response property \(.) may carry secret or raw provider data")
  ]
| unique
| if . == [] then true else error("\n" + (map("FAIL: " + .) | join("\n"))) end
JQ
