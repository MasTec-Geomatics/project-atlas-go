# 0017 — Reference database architecture

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Risk Management and Estimating need shared public and licensed GIS data, initially for Texas and expanding across the contiguous US.

## Decision Drivers

Preserve whole-layer discovery, incremental state refresh and data provenance.

## Considered Options

Per-state tables complicate discovery and administration. Subject schemas with state-tagged rows support state refreshes and regional queries.

## Decision

Keep subject schemas, state-tagged layer tables, staging, source configuration, load history and source checks within the `reference` database. Use full-detail Census TIGER/Line state, county and place boundaries.

## Positive Consequences

New state coverage can be added without new state-specific tables.

## Negative Consequences

Large refreshes can contend on layer locks and shared connections.

## Risks and Mitigations

Index spatial queries, bound refresh concurrency and validate geometry and source licensing before publication.

## Implementation Constraints

Store reference geometry in EPSG:4326. Where the design defines a unique provider key for a clipped feature, include state in that key. Verify actual layer constraints during baselining. Places may cross counties, so use spatial overlap for place-to-county queries. Preserve Census GEOIDs and provider lineage.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0017-reference-database.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0021-reference-data-by-state-and-boundaries.md`
