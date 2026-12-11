# 0018 — Reference data ingestion and transactional publication

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

External sources change independently. Readers need the prior complete state slice until a new load commits.

## Decision Drivers

Keep acquisition configurable and publication atomic without coupling work to HTTP requests.

## Considered Options

Direct writes expose partial results. Provider-specific pipelines duplicate handling. Shared staging and transactional publication support repeatable refresh.

## Decision

Submit validated layer/state requests through the versioned admin API and run Go-orchestrated GDAL/OGR ingestion outside the API. Use database source configuration, staging and atomic per-state publication.

## Positive Consequences

Failed refreshes preserve previous data. Workers can enforce provider and database resource limits.

## Negative Consequences

Variable schemas, provider outages and uncertain commits require explicit recovery.

## Risks and Mitigations

Share reusable downloads, enforce overall and per-host limits, stage outlines before dependent loads, bound GDAL and SQL waits, and clean up staging. Keep reusable failure downloads according to cache policy. Reconcile from persisted outcomes after uncertain commits.

## Implementation Constraints

Resolve enabled state sources before federal fallback from one configuration snapshot, with an explicit federal-only override. Support file, service and supported shares, archive extraction, coordinate transformation, filters, clipping and dynamic columns. Serialize swaps per layer and commit row replacement, state view and success together. Preserve cancellation, progress and source fingerprints. Change checks are independent and never start a load.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0018-reference-data-loading.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0021-reference-data-by-state-and-boundaries.md`
