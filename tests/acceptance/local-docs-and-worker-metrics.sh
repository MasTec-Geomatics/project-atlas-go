#!/usr/bin/env bash

# Static acceptance tests for:
#   #28  development-only local API documentation (GET /docs)
#   #27  worker lifecycle metrics (queued, running, terminal outcomes)
#
# Only repository files are read. No server, database, network, global
# configuration or production resource is used. Expectations come from the
# task requirements and ADR 0023 (OpenTelemetry instrumentation, bounded metric
# label cardinality, OTLP push through the collector).

# pipefail is deliberately off: `grep -q` closing a pipe early would otherwise
# turn a match into a spurious failure.
set -eu

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
api="$root/api"
total=0
failed=0

pass() { total=$((total + 1)); }
fail() {
    total=$((total + 1))
    failed=$((failed + 1))
    printf 'FAIL: %s\n' "$*" >&2
}

# expect LABEL CONDITION-COMMAND...
expect() {
    local label="$1"
    shift
    if "$@"; then pass; else fail "$label"; fi
}

# Production Go sources: no tests, no generated code, no sqlc output.
go_sources() {
    find "$1" -type f -name '*.go' ! -name '*_test.go' ! -name '*.gen.go' \
        ! -path '*/testdata/*' ! -path '*/vendor/*' | sort
}

# Print file contents without whole-line Go comments.
code() { grep -hvE '^[[:space:]]*//' "$@" 2>/dev/null || true; }

# any_match REGEX FILE...: true if any file contains the pattern (code only).
any_match() {
    local pattern="$1" file
    shift
    for file in "$@"; do
        if code "$file" | grep -Eq -- "$pattern"; then return 0; fi
    done
    return 1
}

# ---------------------------------------------------------------------------
# #28 Local documentation
# ---------------------------------------------------------------------------

mapfile -t go_files < <(go_sources "$api")
route_files=()
page_files=()
for file in "${go_files[@]}"; do
    if code "$file" | grep -Eq '"(GET )?/docs"'; then route_files+=("$file"); fi
    if code "$file" | grep -Eiq '<!doctype html|<html|<script'; then page_files+=("$file"); fi
done
mapfile -t asset_files < <(find "$api" -type f \
    \( -name '*.html' -o -name '*.htm' -o -name '*.js' -o -name '*.mjs' -o -name '*.css' -o -name '*.svg' \) \
    ! -path '*/testdata/*' ! -path '*/node_modules/*' ! -path '*/vendor/*' | sort)

# The documentation surface is every file that registers /docs, renders the
# page, or ships a page asset.
surface=("${route_files[@]}" "${page_files[@]}" "${asset_files[@]}")

has_page() { ((${#page_files[@]} + ${#asset_files[@]} > 0)); }

expect "a production Go source must register GET /docs" \
    test "${#route_files[@]}" -gt 0

get_registered() {
    local file
    for file in "${route_files[@]}"; do
        if code "$file" | grep -E '"(GET )?/docs"' | grep -Eq 'Get\(|MethodGet|"GET /docs"'; then
            return 0
        fi
    done
    return 1
}
expect "/docs must be registered for GET only (Get(, MethodGet or \"GET /docs\")" get_registered

# Other methods must not be registered for /docs.
no_other_methods() {
    local file
    for file in "${route_files[@]}"; do
        if code "$file" | grep -E '"/docs"' | grep -Eq '\.(Post|Put|Patch|Delete|Handle|Method)\(|MethodPost|MethodPut|MethodPatch|MethodDelete'; then
            return 1
        fi
    done
    return 0
}
expect "/docs must not be registered for non-GET methods" no_other_methods

expect "a documentation page (HTML) must exist in the API sources or assets" has_page

# The page loads the specification from the same origin, as an absolute path.
refers_to_spec() {
    local file
    for file in "${page_files[@]}" "${asset_files[@]}"; do
        if code "$file" | grep -Eq "(^|[^A-Za-z0-9_./:-])/openapi\\.json"; then return 0; fi
    done
    return 1
}
expect "the documentation page must load the same-origin /openapi.json" refers_to_spec

# No external resources: absolute, protocol-relative or other-scheme URLs.
external_resources() {
    local file hits=1
    for file in "${surface[@]}"; do
        if code "$file" | grep -En \
            -e '(https?|wss?|ftp)://' \
            -e '["'"'"'(=][[:space:]]*//[A-Za-z0-9]' \
            -e '@import[[:space:]]+(url\()?["'"'"']?(https?:)?//' \
            -e 'fonts\.(googleapis|gstatic)\.com|cdn\.|unpkg\.com|jsdelivr|cdnjs' >/dev/null; then
            printf '  external resource reference in %s\n' "${file#"$root"/}" >&2
            hits=0
        fi
    done
    return "$hits"
}
if external_resources; then
    fail "the documentation surface must not reference external resources"
else
    pass
fi

# A documentation page that loads nothing external must still be able to render
# the contract: it needs a script or an embedded viewer, not only a link.
renders_contract() {
    local file
    for file in "${page_files[@]}" "${asset_files[@]}"; do
        if code "$file" | grep -Eiq '<script|fetch\(|XMLHttpRequest'; then return 0; fi
    done
    return 1
}
expect "the documentation page must load and render the specification itself (script using fetch)" renders_contract

# Development only. APP_ENV=development is the established convention
# (api/internal/identity/clerk.go and deploy/local/doppler.env.example).
gated() {
    local file
    for file in "${route_files[@]}" "$api/cmd/atlas-api/main.go"; do
        [[ -f "$file" ]] || continue
        if code "$file" | grep -Eq '"development"'; then return 0; fi
    done
    return 1
}
expect "the /docs route must be gated on the \"development\" environment" gated

# The gate must read the environment from configuration the API already uses.
gate_source() {
    any_match 'APP_ENV' "${route_files[@]}" "$api/cmd/atlas-api/main.go"
}
expect "the development gate must derive from APP_ENV" gate_source

# The development-only page must not be wired in unconditionally from main.
not_in_worker() {
    local files
    mapfile -t files < <(go_sources "$api/cmd/atlas-worker")
    ! any_match '"/docs"' "${files[@]}"
}
expect "the worker must not serve /docs" not_in_worker

# Local documentation for the feature, in the local environment guide.
guide="$root/deploy/local/README.md"
doc_mentions() {
    [[ -f "$guide" ]] || return 1
    grep -Eq '(^|[^A-Za-z0-9_/])/docs([^A-Za-z0-9_]|$)' "$guide" &&
        grep -Eq '/openapi\.json' "$guide" &&
        grep -Eiq 'development' "$guide"
}
expect "deploy/local/README.md must document development-only /docs and /openapi.json" doc_mentions

# ---------------------------------------------------------------------------
# #27 Worker lifecycle metrics
# ---------------------------------------------------------------------------

mapfile -t worker_files < <(
    go_sources "$api/internal/execution"
    go_sources "$api/cmd/atlas-worker"
)
# Generated sqlc packages are not worker logic.
filtered=()
for file in "${worker_files[@]}"; do
    case "$file" in */executiondb/*) ;; *) filtered+=("$file") ;; esac
done
worker_files=("${filtered[@]}")

metric_files=()
for file in "${worker_files[@]}"; do
    if code "$file" | grep -Eq 'otel\.Meter\(|GetMeterProvider\(|go\.opentelemetry\.io/otel/metric"'; then
        metric_files+=("$file")
    fi
done

expect "worker code (internal/execution or cmd/atlas-worker) must create OpenTelemetry instruments" \
    test "${#metric_files[@]}" -gt 0

# Instruments come from the global provider that telemetry.Setup installs, so
# the worker never builds its own provider or exporter.
global_provider() { any_match 'otel\.Meter\(|otel\.GetMeterProvider\(\)' "${metric_files[@]}"; }
expect "instruments must come from the global OpenTelemetry meter provider" global_provider

no_own_provider() {
    ! any_match 'NewMeterProvider|NewPeriodicReader|otlpmetric|SetMeterProvider' "${worker_files[@]}"
}
expect "worker code must not construct its own meter provider or exporter" no_own_provider

setup_kept() {
    any_match 'telemetry\.Setup\(' "$api/cmd/atlas-worker/main.go"
}
expect "the worker must keep initializing OpenTelemetry through telemetry.Setup" setup_kept

# Queue state: a point-in-time value, so a gauge-like instrument.
has_state_gauge() {
    any_match 'Int64ObservableGauge|Int64ObservableUpDownCounter|Int64UpDownCounter|Int64Gauge|Float64ObservableGauge' "${metric_files[@]}"
}
expect "queued and running work need a gauge or up/down counter instrument" has_state_gauge

# Terminal outcomes: a monotonic counter recorded by the worker.
has_outcome_counter() {
    any_match 'Int64Counter\(|Int64ObservableCounter\(' "${metric_files[@]}"
}
expect "terminal outcomes need a counter instrument" has_outcome_counter

recorded() {
    any_match '\.Add\(|\.Record\(|RegisterCallback|\.Observe\(' "${worker_files[@]}"
}
expect "worker code must record measurements (Add, Record or an observable callback)" recorded

# Every lifecycle state is named in the instrumentation. The execution status
# vocabulary is queued, running, succeeded, failed and canceled (worker.go).
for state in queued running succeeded failed 'cancel{1,2}ed'; do
    named() { any_match "\"[^\"]*(${state})[^\"]*\"" "${metric_files[@]}"; }
    expect "metric instrumentation must name the lifecycle state '${state}'" named
done

# Terminal outcomes are tied to the real transitions: the metrics source is
# either the file that finishes executions or is called from it.
outcome_wired() {
    local file
    for file in "$api"/internal/execution/worker.go "$api"/internal/execution/store.go; do
        [[ -f "$file" ]] || continue
        if code "$file" | grep -Eq '\.(Add|Record)\(|metrics?\.|[Oo]utcome\(|observe[A-Z]|record[A-Z][A-Za-z]*(Outcome|Metric)'; then
            return 0
        fi
    done
    # Alternatively all recording lives in a metrics file that is observed.
    any_match '\.Add\(' "${metric_files[@]}"
}
expect "terminal outcomes must be recorded where executions finish" outcome_wired

# Bounded label cardinality (ADR 0023): no run, job, execution, trace, URL or
# source identifiers as metric attributes.
bounded_labels() {
    local file bad=0
    for file in "${metric_files[@]}"; do
        if code "$file" | grep -Ei 'WithAttributes|attribute\.(String|Int|Int64)\(' |
            grep -Eiq '(run|job|execution|trace|span|source|dataset|request)[_.]?id|url|uri|err\.Error'; then
            printf '  unbounded metric attribute in %s\n' "${file#"$root"/}" >&2
            bad=1
        fi
    done
    return "$bad"
}
# Exclude span attributes: the check applies only to files that create instruments
# and only to attribute constructors on the lines of that file. A file shared
# with tracing must keep identifiers out of metric attribute sets.
if bounded_labels; then pass; else fail "metric attributes must stay low-cardinality (no run/job/execution/trace/URL/error text)"; fi

# OpenTelemetry only: no alternative metric system and no worker HTTP listener.
mapfile -t all_go < <(go_sources "$api")
only_otel() {
    ! any_match 'prometheus/client_golang|"expvar"|statsd|go-metrics|datadog|armon/go-metrics|otel/exporters/prometheus|promhttp' "${all_go[@]}"
}
expect "metrics must use OpenTelemetry only (no Prometheus client, expvar or statsd in Go sources)" only_otel

mod_clean() {
    ! grep -Eq 'otel/exporters/prometheus|^[[:space:]]*github\.com/prometheus/client_golang[[:space:]]+[^[:space:]]+[[:space:]]*$|statsd|datadog' "$api/go.mod"
}
expect "api/go.mod must not require a non-OpenTelemetry metrics library as a direct dependency" mod_clean

no_worker_listener() {
    ! any_match '"net/http"|ListenAndServe|"/metrics"|promhttp|net\.Listen' "${worker_files[@]}"
}
expect "the worker must not open a scrape or HTTP endpoint for metrics" no_worker_listener

# The API process must not become the worker's metrics source either.
no_metrics_route() {
    ! any_match '"/metrics"' "${all_go[@]}"
}
expect "no /metrics endpoint may be registered by any Go source" no_metrics_route

printf '%d checks, %d failed\n' "$total" "$failed"
((failed == 0))
