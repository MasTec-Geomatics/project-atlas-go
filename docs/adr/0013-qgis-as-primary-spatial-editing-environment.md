# 0013 — QGIS as primary spatial editing environment

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Geomatics needs desktop editing and QA while Risk Management and Estimating need consistent published layers.

## Decision Drivers

Preserve specialist editing tools and shared spatial conventions.

## Considered Options

Browser GIS editing adds significant complexity. Desktop QGIS supports established editing and analysis workflows.

## Decision

Use QGIS for desktop analysis, authorized operational edits and quality control. Preserve shared default reference layer styles in `public.layer_styles`.

## Positive Consequences

Staff can use a shared reference catalogue with consistent styles.

## Negative Consequences

Direct database access needs separate credentials, auditing and grant management.

## Risks and Mitigations

Restrict operational editing by role and audit it in PostgreSQL. Give reference readers access to default styles and reserve style writes for approved maintainers.

## Implementation Constraints

Keep the web application focused on visualization, discovery and workflows. Preserve the QGIS-compatible style columns and PostgreSQL permissions.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0004-qgis-editing.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0023-shared-qgis-layer-styles.md`
