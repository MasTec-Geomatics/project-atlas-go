# 0019 — Read-only reference database access

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

QGIS readers need direct access to published layers and shared styles while maintainers must refresh them.

## Decision Drivers

Enforce least privilege and attribute database actions to individual identities.

## Considered Options

A shared credential weakens attribution. API-only access loses direct QGIS connectivity. Individual logins with database group grants preserve both.

## Decision

Use direct QGIS connections to `reference` with certificate and hostname verification. Give individual reader logins read-only group privileges. Restrict maintainer and service privileges to approved duties.

## Positive Consequences

Database grants enforce access independently of the frontend.

## Negative Consequences

Managing direct logins and trust material adds operational work.

## Risks and Mitigations

Test grants on existing and future objects, including style access. Protect login lifecycle actions and credentials and restrict access to `atlas`.

## Login administration

Database administrators manage individual logins, password changes and group memberships directly in PostgreSQL. Review existing sessions when removing access. Atlas application roles confer no direct database privileges.

Historical Python ADR 0022 describes delegated login management. That portal workflow is out of scope for Go. [Go ADR 0022](0022-provider-communication-rate-limiting-and-failure-recovery.md) governs provider communication, rate limiting and failure recovery.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0019-reference-data-access.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0022-reference-login-management-atlas.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0023-shared-qgis-layer-styles.md`
