# 0017 — Reference database architecture

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Amended** — 2026-12-11 (project owner approval in the ETL architecture brief)

## Context

Risk Management and Estimating need shared public and licensed GIS data, initially for Texas and expanding across the contiguous US.

## Decision Drivers

Preserve whole-layer discovery, incremental state refresh and data provenance.

## Considered Options

Per-state tables complicate discovery and administration. Subject schemas with state-tagged rows support state refreshes and regional queries.

## Decision

Keep separate `atlas` and `reference` databases, connection pools and migration histories. Within `reference`, retain subject schemas, state-tagged published layers, staging and the ingestion registry and history. Publish and refresh by state, and preserve individual QGIS access under [ADR 0019](0019-read-only-reference-database-access.md). Use full-detail Census TIGER/Line state, county and place boundaries.

| Logical entity | Responsibility |
| --- | --- |
| Provider | Publisher identity, attribution and shared acquisition policy. |
| Dataset | Logical layer identity and publication contract. A dataset can have multiple sources. |
| Source | A dataset distribution associated with a provider and geographic scope. National, state, regional, county and supplemental distributions can be represented. |
| Source configuration revision | Historical, attributable settings used to construct immutable run snapshots. Retain configuration and retrieval fingerprints where needed for compatibility, keeping retrieval equivalence distinct from revision identity. |
| Acquisition artifact | Reference to persisted bytes, manifest, verification status and associated source/version evidence. |
| Load run | Dataset, state, selection mode, effective configuration snapshot, job correlation, progress and execution outcome. |
| Pipeline stage run | Stage attempts, input and output references, progress, diagnostics and outcomes. |
| Source health and version check | Timestamped observations scoped to effective retrieval settings, distinct from the installed version. |
| Refresh schedule | Authorized scope, cadence and refresh policy. |
| Publication provenance | Installed state slice linked to the run, source revisions, artifact versions, transformations, validation and licensing evidence. |

These responsibilities describe a logical model. Physical tables, constraints and migration baselines remain [open](../open-decisions.md).

For a dataset and state, select the enabled state source set when present and otherwise use the enabled federal set. An explicit federal-only request selects the federal set even when a state set exists. Preserve existing multi-source behavior within the selected set. Regional, county and supplemental distributions do not change selection or merging until expanded rules are documented and approved.

## Positive Consequences

New state coverage can be added without new state-specific tables.

## Negative Consequences

Large refreshes can contend on layer locks and shared connections.

## Risks and Mitigations

Index spatial queries and bound refresh concurrency. Publication validation follows [ADR 0024](0024-dataset-validation-and-schema-management.md).

## Implementation Constraints

Store published reference geometry in EPSG:4326 and preserve provider lineage, licensing and attribution. Maintain spatial indexes for published spatial queries. Where the design defines a unique provider key for a clipped feature, include state in that key. Verify actual layer constraints during baselining. Places may cross counties, so use spatial overlap for place-to-county queries. Preserve Census GEOIDs and provider lineage.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0017-reference-database.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0021-reference-data-by-state-and-boundaries.md`
