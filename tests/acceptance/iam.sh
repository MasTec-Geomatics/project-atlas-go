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

# The filters need jq 1.6 or later (IN, ltrimstr, getpath, objects, arrays).
jq_version="$(jq --version)"
jq_version="${jq_version#jq-}"
if [[ "$(printf '%s\n1.6\n' "${jq_version%%-*}" | sort -V | head -n1)" != "1.6" ]]; then
    echo "FAIL: jq 1.6 or later is required, found $jq_version" >&2
    exit 1
fi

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

# OpenAPI 3.1 schemas follow JSON Schema 2020-12: "type" may be an array.
def istype($t): (.type? | if type == "array" then any(.[]; . == $t) else . == $t end);

def actions: [flat([]) | .properties.action? | select(type == "object") | deref];
def pinned($v): [actions[] | select(.const == $v or .enum == [$v])] | length > 0;
def requires($n): [flat([]) | .required? // [] | .[]] | index($n) != null;
def defines($n): [flat([]) | .properties? // {} | select(has($n))] | length > 0;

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
   "GET /api/v1/iam/employees/{id}/links",
   "GET /api/v1/iam/employees/{id}/enrollments",
   "POST /api/v1/iam/employees",
   "POST /api/v1/iam/roles",
   "POST /api/v1/iam/enrollments/prove",
   "GET /api/v1/iam/employees/{id}/database",
   "GET /api/v1/iam/database/self",
   "POST /api/v1/iam/database",
   "POST /api/v1/iam/database/credential"] as $expected
| "GET /api/v1/iam/employees/{id}/database" as $dbread_id
| "GET /api/v1/iam/database/self" as $dbself_id
| "POST /api/v1/iam/database" as $dbcmd_id
| "POST /api/v1/iam/database/credential" as $cred_id
| ["create", "assign", "disable", "remove", "reset", "reenable"] as $dbactions
| ["setup", "rotate"] as $credactions
| "POST /api/v1/iam/enrollments/prove" as $prove_id
| "POST /api/v1/iam/roles" as $roles_id
| "revoke_role" as $revoke
| [$iam[] | select(.id | startswith("POST "))] as $cmds
# Every command takes an action except the single-purpose proof command.
| [$cmds[] | select(.id != $prove_id)] as $actioncmds
| [$cmds[] | select(.id == $prove_id)] as $prove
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
# The command object itself: the body and the schemas it merges or selects
# through refs, allOf, oneOf and anyOf. Never a property or item subschema, so
# a condition on an optional property cannot stand in for the command's own.
def cmdnodes($seen):
    if type != "object" then empty
    elif has("$ref") then
        (.["$ref"]) as $r
        | if ($seen | index($r)) then empty else (deref | cmdnodes($seen + [$r])) end
    else ., (((.allOf, .oneOf, .anyOf) | arrays | .[]) | cmdnodes($seen))
    end;
def cmdscope: [body | cmdnodes([])];
def revoke_enum: [cmdscope[] | actions[] | select(((.enum // []) | index($revoke) != null) or .const == $revoke)] | length > 0;
def legacy_revoke: [bodynodes[] | actions[] | select(((.enum // []) | index("revoke") != null) or .const == "revoke")] | length > 0;
def variants: [cmdscope[] | select(pinned($revoke))];
def conditionals: [cmdscope[] | select(has("if") and (.if | pinned($revoke)))];
# An array node, and the closed, explicitly shaped record its items must be.
def isarray: istype("array") or has("items");
def closed_record: [.items | flat([]) | select(.additionalProperties == false)] | length > 0;
def shaped_record: [.items | flat([]) | select(istype("object") and ((.properties // {}) | length > 0))] | length > 0;
def unconstrained: . as $n | ["type", "const", "enum", "allOf", "oneOf", "anyOf", "properties"] | all(.[]; . as $k | $n | has($k) | not);
def variant_ok: requires("assignment_id") and defines("assignment_id");
def conditional_ok: [.then | flat([]) | .required? // [] | .[]] | index("assignment_id") != null;
# The proof command's own top-level fields, merged through allOf.
def topfields: [body | flat([]) | .properties? // {} | keys[]] | unique;

# Phase 6 (ADR 0028 database accounts): the four database operations.
def dbops: [$iam[] | select(.id | IN($dbread_id, $dbself_id, $dbcmd_id, $cred_id))];
def actionset: [bodynodes[] | actions[]
    | ((.enum // [])[]), (select(has("const")) | .const)] | unique;
# Keep identifiers and versions lossless through TypeScript. A type union
# containing a number also permits a client to lose precision.
def decimal_string: deref | (.type == "string" or .type == ["string"]) and ((.pattern | type) == "string")
    and (.pattern as $p
         | (["1", "42", "1234567890", "9007199254740993"] | all(.[]; test($p)))
           and (["", "0", "-1", "01", "1.5", "abc", "+1", " 1", "1 "] | all(.[]; test($p) | not)));
def numfields: [bodynodes[], (success[] | nodes([]))] | .[]
    | (.properties? // {}) | to_entries[] | select(.key | IN("version", "user_id"));
def invalid_decimals: numfields | select(.value | decimal_string | not);
def pwnodes: [bodynodes[] | (.properties? // {}) | select(has("password")) | .password | deref];

# OpenAPI 3.1 is required, and so is a jq that implements the filters used.
(.openapi | type == "string" and test("^3\\.1\\.[0-9]+$")) as $is31
| [
    (if $is31 then empty else "contracts/openapi.json: openapi must be 3.1.x" end),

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
                                  and ((.schema | deref | if type == "object" and has("type") then istype("string") else true end)))] | length != 1)
     | "\(.id): must require exactly one string Idempotency-Key header parameter"),
    ($actioncmds[] | select(body != null)
     | select([bodynodes[] | select(requires("action"))] | length == 0)
     | "\(.id): request body must require an action"),
    ($actioncmds[] | select(body != null)
     | select([bodynodes[] | actions[] | select(((.enum // []) | length) > 0 or has("const"))] | length == 0)
     | "\(.id): action must be a bounded enum or const"),

    # The single-purpose proof command has enrollment_id as its sole field and
    # no action, which would otherwise select an unrelated behavior.
    ($prove[] | select(body != null)
     | select(topfields != ["enrollment_id"] or (body | requires("enrollment_id") | not))
     | "\(.id): enrollment_id must be the sole, required command field (found \(topfields | @json))"),
    ($prove[] | select(body != null)
     | select([bodynodes[] | select(defines("action") or requires("action"))] | length > 0)
     | "\(.id): must not define or require an action"),
    ($prove[] | select(body != null)
     | select([body | flat([]) | select(.additionalProperties == false)] | length == 0)
     | "\(.id): request body must set additionalProperties false so enrollment_id stays the sole field"),
    ($prove[] | select(body != null)
     | select([body | flat([]) | select(has("oneOf") or has("anyOf") or has("if"))] | length > 0)
     | "\(.id): request body must be one plain object, not a variant union"),
    ($iam[] | select(.id | startswith("GET "))
     | select([.params[] | select(.in == "header" and (.name | ascii_downcase) == "idempotency-key")] | length > 0)
     | "\(.id): a read must not take an Idempotency-Key"),

    # IAM-5-D04: revoke names the assignment instance.
    # The action value is the policy package's Revoke constant, revoke_role.
    ($cmds[] | select(.id == $roles_id) | select(body != null) | select(revoke_enum | not)
     | "\(.id): action must include \($revoke)"),
    ($cmds[] | select(body != null) | select(legacy_revoke)
     | "\(.id): action value \"revoke\" is not approved, use \($revoke)"),
    ($cmds[] | select(body != null) | select(revoke_enum)
     | select((variants | length) + (conditionals | length) == 0)
     | "\(.id): \($revoke) must be pinned to a variant or if/then condition that requires assignment_id"),
    ($cmds[] | select(body != null) | variants[] | select(variant_ok | not)
     | "\($revoke) variant must require and define assignment_id"),
    ($cmds[] | select(body != null) | select(conditionals | length > 0)
     | select(body | defines("assignment_id") | not)
     | "\(.id): conditional \($revoke) must define assignment_id"),
    ($cmds[] | select(body != null) | conditionals[] | select(conditional_ok | not)
     | "conditional \($revoke) must require assignment_id"),
    # A client reads the assignment instance before it can revoke it.
    ($access[] | select([success[] | nodes([]) | .properties.assignment_id? | select(. != null)] | length == 0)
     | "\(.id): response must expose each assignment_id"),
    ($access[] | select([.params[] | select(.in == "path" and .name == "id" and .required == true)] | length != 1)
     | "\(.id): must require the id path parameter"),

    # Safe audit: closed, allowlisted fields and no secret-bearing names.
    ($audit[] | select(success | length == 0)
     | "\(.id): must define a JSON success response"),
    ($audit[] | success[] | nodes([])
     | select(istype("object") or has("properties") or has("additionalProperties"))
     | select(.additionalProperties != false)
     | "GET /api/v1/iam/audit: every response object must set additionalProperties false (allowlist)"),
    ($audit[] | success[] | nodes([])
     | select(istype("object") and (has("properties") | not) and (has("allOf") | not))
     | "GET /api/v1/iam/audit: free-form objects are not an allowlist"),
    ($audit[] | select([success[] | nodes([]) | select(isarray)] | length == 0)
     | "\(.id): response must contain an array of audit records"),
    ($audit[] | success[] | nodes([]) | select(isarray) | select(closed_record | not)
     | "GET /api/v1/iam/audit: array items must be closed records with additionalProperties false"),
    ($audit[] | success[] | nodes([]) | select(isarray) | select(shaped_record | not)
     | "GET /api/v1/iam/audit: array items must be an object schema with explicit properties, not {} or a bare type"),
    ($audit[] | success[] | nodes([]) | select(unconstrained)
     | "GET /api/v1/iam/audit: unconstrained schema ({}) is not allowed in the response"),
    ($audit[] | success[] | nodes([]) | .properties? | objects | to_entries[]
     | select(.value | type != "object")
     | "GET /api/v1/iam/audit: property \(.key) must be an explicit schema object"),
    # Phase 6 database operations: exact actions, positive decimal identifiers,
    # an employee-selected write-only password and no secret in any response.
    (dbops[] | select(.id | startswith("GET "))
     | select(success | length == 0)
     | "\(.id): must define a JSON success response"),
    (dbops[] | select(.id == $dbread_id)
     | select([.params[] | select(.in == "path" and .name == "id" and .required == true)] | length != 1)
     | "\(.id): must require the id path parameter"),
    (dbops[] | select(.id == $dbself_id)
     | select([.params[] | select(.in == "path")] | length > 0)
     | "\(.id): self read must not take a path identifier"),
    ($cmds[] | select(.id == $dbcmd_id) | select(body != null)
     | select(actionset != ($dbactions | sort))
     | "\(.id): actions must be exactly \($dbactions | @json), found \(actionset | @json)"),
    ($cmds[] | select(.id == $cred_id) | select(body != null)
     | select(actionset != ($credactions | sort))
     | "\(.id): actions must be exactly \($credactions | @json), found \(actionset | @json)"),
    # Regression fixture: a positive integer schema still loses precision in JavaScript.
    ({type: "integer", minimum: 1} as $int
     | {op: {responses: {}}}
     | .op.requestBody.content["application/json"].schema.properties = {user_id: $int, version: $int}
     | select([invalid_decimals | .key] | sort != ["user_id", "version"])
     | "database operations: failed to reject integer schemas for user_id and version"),
    (dbops[] | . as $o | invalid_decimals
     | "\($o.id): \(.key) must be a positive decimal string"),
    (if [dbops[] | numfields | select(.key == "version")] | length == 0
     then "database operations: version must be defined as a positive decimal string" else empty end),
    (if [dbops[] | numfields | select(.key == "user_id")] | length == 0
     then "database operations: user_id must be defined as a positive decimal string" else empty end),
    ($cmds[] | select(.id == $cred_id) | select(body != null)
     | select(pwnodes | length == 0)
     | "\(.id): body must define the employee-selected password"),
    ($cmds[] | select(.id == $cred_id) | select(body != null) | pwnodes[]
     | select(.writeOnly != true or (istype("string") | not))
     | "\($cred_id): password must be a string schema with writeOnly true"),
    ($cmds[] | select(.id == $dbcmd_id) | select(body != null)
     | select(pwnodes | length > 0)
     | "\(.id): an administrator command must not accept a password"),
    (dbops[] | . as $o | success[] | nodes([]) | select(.writeOnly == true)
     | "\($o.id): a response must not contain a writeOnly property"),
    ($iam[] | . as $o | success[] | nodes([]) | (.properties? // {}) | keys[]
     | select(test($unsafe; "i"))
     | "\($o.id): response property \(.) may carry secret or raw provider data")
  ]
| unique
| if . == [] then true else error("\n" + (map("FAIL: " + .) | join("\n"))) end
JQ
