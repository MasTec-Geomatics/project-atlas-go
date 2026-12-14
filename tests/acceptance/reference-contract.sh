#!/usr/bin/env bash

# Acceptance tests for the reference API contract in contracts/openapi.json.
# Reads only the published contract: no server, database or network is used.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# Every failed expectation is collected, so one run reports all of them.
# -e also rejects an empty contract, which would otherwise produce no output.
jq -e -f /dev/stdin "$root/contracts/openapi.json" >/dev/null <<'JQ'
. as $root

# Local references only. An unresolved target becomes null and fails its checks.
| def target:
    .["$ref"] as $ref
    | if $ref | startswith("#/") then
        $root | getpath($ref | ltrimstr("#/") | split("/")
            | map(gsub("~1"; "/") | gsub("~0"; "~")))
      else error("unsupported non-local reference: \($ref)") end;
def resolve:
    if type == "object" and has("$ref") then target | resolve else . end;

# Whether a schema allows a value, for the keywords these expectations use.
def accepts($v):
    if . == true then true
    elif type != "object" then false
    else . as $s
    | (if has("$ref") then target | accepts($v) else true end)
      and (if has("type") then
             [$s.type] | flatten
             | any(. == ($v | type) or (. == "integer" and ($v | type) == "number" and ($v | floor) == $v))
           else true end)
      and (if has("enum") then any($s.enum[]; . == $v) else true end)
      and (if has("const") then $s.const == $v else true end)
      and (if has("pattern") and ($v | type) == "string" then $s.pattern as $p | $v | test($p) else true end)
      and (if has("anyOf") then any($s.anyOf[]; accepts($v)) else true end)
      and (if has("oneOf") then ([$s.oneOf[] | select(accepts($v))] | length) == 1 else true end)
      and all($s.allOf[]?; accepts($v))
      and (if has("items") and ($v | type) == "array" then all($v[]; . as $e | $s.items | accepts($e)) else true end)
    end;

# A schema together with everything it pulls in through $ref and allOf.
def parts:
    if type == "object" then
        ., (if has("$ref") then target | parts else empty end), (.allOf[]? | parts)
    else empty end;

# expect_field(label; name; good; bad): the property exists, allows every good
# value and refuses every bad one.
def expect_field($where; $name; $good; $bad):
    [parts | .properties[$name]? | select(. != null)] as $found
    | if $found == [] then "\($where): missing property \($name)"
      else
        ($good[] as $v | select(all($found[]; accepts($v)) | not)
            | "\($where).\($name) must allow \($v | tojson)"),
        ($bad[] as $v | select(all($found[]; accepts($v)))
            | "\($where).\($name) must refuse \($v | tojson)")
      end;

def operation($path; $method): $root.paths[$path][$method];
def body($path; $method):
    operation($path; $method).requestBody | resolve | .content["application/json"].schema;
def response($path; $method; $status):
    operation($path; $method).responses[$status] | resolve;

"/api/v1/reference/sources" as $sources
| "/api/v1/reference/sources/{source_id}" as $source
| "/api/v1/reference/sources/checks" as $checks
| "/api/v1/reference/loads" as $loads
| "/api/v1/reference/loads/{run_id}/cancel" as $cancel

| ["https://data.example.org/a.gpkg", "https://data.example.org/{state}/{fips}.zip"] as $https
| ["http://data.example.org/a.gpkg", "ftp://data.example.org/a.gpkg", "//data.example.org/a.gpkg",
   "xhttps://data.example.org/a.gpkg", "http://data.example.org/?next=https://example.org", null] as $not_https

| [
    (body($sources; "post") | expect_field("create"; "download_url"; $https; $not_https)),

    (body($source; "patch")
     | . as $patch
     | ([
          ["download_url", $https, $not_https],
          ["access_type", ["file", "service", "share"], [null]],
          ["format", ["GPKG"], [null]],
          ["clip_to_state", [true, false], [null]],
          ["is_enabled", [true, false], [null]],
          ["is_heavy", [true, false], [null]],
          ["license", ["Public domain", null], []]
        ][] as [$name, $good, $bad]
        | ($patch | expect_field("patch"; $name; $good; $bad)),
          (select(any($patch | parts | .required[]?; . == $name))
           | "patch.\($name) must be optional"))),

    # Success is a stream of JSON lines, not a single JSON document.
    ([operation($checks; "post").responses // {} | to_entries[]
      | select(.key | startswith("2"))
      | {status: .key, types: (.value | resolve | .content // {} | keys)}]
     | select(. != [{status: "200", types: ["application/x-ndjson"]}])
     | "POST source checks must advertise only NDJSON on success, got \(tojson)"),

    (([$cancel, "post"], [$source, "patch"]) as [$path, $method]
     | select(response($path; $method; "400").content["text/plain"] == null)
     | "\($method) \($path) must declare a text/plain 400 for an invalid path ID"),

    (([$sources, "post"], [$source, "patch"]) as [$path, $method]
     | response($path; $method; "422").content["application/json"].schema
     | expect_field("\($method) \($path) 422"; "detail";
           ["message"]; [null, 1, {}, [], ["message"]])),

    (response($loads; "post"; "422").content["application/json"].schema
     | expect_field("post \($loads) 422"; "detail";
           [["first", "second"]];
           [null, "message", {}, [1], [{loc: ["body"], msg: "m", type: "t"}]]))
  ]
| if . == [] then true else error("\n" + (map("FAIL: " + .) | join("\n"))) end
JQ
