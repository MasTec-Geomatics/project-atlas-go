# 0014 — Enterprise integrations and data ownership

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Atlas supports Geomatics workflows alongside MasTec corporate systems.

## Decision Drivers

Preserve authoritative ownership and reduce duplicate data entry.

## Considered Options

Duplicating corporate records creates competing ownership. Approved synchronization and references preserve system boundaries.

## Decision

Keep Procore authoritative for corporate projects and collaboration. Atlas owns departmental tasks, assignments, progress, standards and release records. Integrate Power BI reporting and Autodesk Docs through authorized supported interfaces.

## Positive Consequences

Geomatics retains operational autonomy with traceable corporate references.

## Negative Consequences

Integrations depend on corporate permissions, source quality and API availability.

## Risks and Mitigations

Document source identifiers, sync direction, refresh rules and license restrictions. Keep integration adapters separate from domain rules and handle failures without corrupting the owning record.

## Implementation Constraints

Support manager assignment and atomically claimed shared tasks, progress updates and blockers. Prefer approved underlying data sources for Power BI inputs. Keep permissions, API availability and integration details open.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0009-enterprise-integrations-and-data-ownership.md`
