# 0004 — PostgreSQL and PostGIS data architecture

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Operational GIS and independently refreshed reference layers have different writers and access policies.

## Decision Drivers

Preserve transactional semantics, spatial accuracy, auditability and data boundaries.

## Considered Options

A common schema simplifies joins but shares a migration and access boundary. Separate databases cost an extra pool and prevent ordinary cross-database joins.

## Decision

Use PostgreSQL with PostGIS and retain the separate `atlas` and `reference` databases, pools and migration histories. Preserve the original schema designs and database-enforced auditing.

## Positive Consequences

Bulk reference refreshes and operational access have distinct ownership boundaries.

## Negative Consequences

Cross-database composition moves to the application. A shared PostgreSQL instance still shares resources and availability.

## Risks and Mitigations

Budget connections across releases, workers and QGIS. Capture direct database edits in an append-only audit trail as well as application writes.

## Implementation Constraints

Preserve SRIDs, geometry types and constraints. Use suitable projections or geography for measurements. Preserve bigint identities, timestamptz, checked text statuses and indexed foreign keys where specified by the design. Record discrepancies before writing migrations.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0001-postgresql-postgis.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0015-database-conventions.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0017-reference-database.md`
