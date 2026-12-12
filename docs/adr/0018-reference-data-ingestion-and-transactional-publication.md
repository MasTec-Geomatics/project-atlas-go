# 0018 — Reference data ingestion and transactional publication

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Amended** — 2026-12-11 (project owner approval in the ETL architecture brief)

## Context

External sources change independently. Readers need the prior complete state slice until a new load commits.

## Decision Drivers

Keep acquisition configurable and publication atomic without coupling work to HTTP requests.

## Considered Options

Direct writes expose partial results. Provider-specific pipelines duplicate handling. Shared staging and transactional publication support repeatable refresh.

## Decision

Submit validated layer/state requests through the versioned admin API. Independent workers execute the logical pipeline.

```text
Plan
  |
Extract
  |
Persist and verify artifact
  |
Transform
  |
Stage
  |
Validate
  |
Publish
  |
Record outcome
```

| Stage | Input and output |
| --- | --- |
| Plan | Validated request and registry state produce an immutable effective configuration snapshot, scope and source selection. |
| Extract | Snapshot and provider policy drive native Go-controlled acquisition, or selection of an eligible retained artifact. |
| Persist and verify artifact | Acquired content or retained artifact and its coverage expectations yield a verified manifest and artifact reference. |
| Transform | Verified artifact and snapshot yield spatial and attribute data prepared using GDAL/OGR and PostGIS. |
| Stage | Transformed data yields isolated publication candidates in PostGIS, including any remaining database-side spatial processing. |
| Validate | Candidate, manifest and validation policy yield recorded results and a publication gate. |
| Publish | Validated candidate yields a committed state slice, associated views, provenance and authoritative success outcome in one transaction. |
| Record outcome | Stage results and publication evidence yield the final execution report. Publication success derives from the outcome committed with the slice. |

Each stage is independently observable with explicit inputs, outputs, execution and stage-level provenance, and retry and recovery boundaries. Reuse a valid artifact after transformation, validation or publication failures. Readers see only committed publication data.

## Positive Consequences

Failed refreshes preserve previous data. Workers can enforce provider and database resource limits.

## Negative Consequences

Variable schemas, provider outages and uncertain commits require explicit recovery.

## Risks and Mitigations

Stage outlines ahead of dependent loads. Bound acquisition, GDAL and SQL waits and propagate cancellation. Clean up temporary resources and staging safely, retaining reusable artifacts under [ADR 0020](0020-geospatial-file-and-object-storage.md). Record structured failures using [ADR 0022](0022-provider-communication-rate-limiting-and-failure-recovery.md).

Serialize publication per layer. Failures before commit, including failed acquisition or validation and canceled or rolled-back publication, preserve the previous committed slice. When commit status is uncertain, reconcile against the authoritative outcome in the reference database before retrying or reporting success, failure or cancellation. A committed refresh remains authoritative even if the worker loses its connection or cannot acknowledge the job.

## Implementation Constraints

Apply [ADR 0017](0017-reference-database-architecture.md) source precedence, including federal-only publication. Support archive and internal layer selection, filtering, CRS transformation, clipping and controlled handling of dynamic columns. Apply [ADR 0024](0024-dataset-validation-and-schema-management.md) before publication and [ADR 0025](0025-source-lifecycle-health-monitoring-and-scheduling.md) for source checks and authorized refreshes. Preserve existing API compatibility and track execution progress independently of telemetry availability. Checkpoint mechanics remain [open](../open-decisions.md).

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0018-reference-data-loading.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0021-reference-data-by-state-and-boundaries.md`
