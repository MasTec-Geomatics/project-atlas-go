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

## Implementation Constraints

Pending owner approval of the amendment below, the original portal login lifecycle remains a requirement. Delegated role administration still requires separate review before implementation.

## Proposed amendment

Upon owner approval, [Go ADR 0028](0028-centralized-identity-and-access-management.md) supersedes the unresolved delegated login management requirement above. Individual QGIS access, existing groups and all other controls in this ADR remain in force.

Under the proposed IAM design, an administrator initiates setup or reset. The employee authenticates freshly and uses a one-use authorization to set their own credential before direct login is enabled. This replaces the initial password, first-login rotation and self-service reset flow described in historical Python ADR 0022. [Go ADR 0022](0022-provider-communication-rate-limiting-and-failure-recovery.md) governs provider communication, rate limiting and failure recovery.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0019-reference-data-access.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0022-reference-login-management-atlas.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0023-shared-qgis-layer-styles.md`
