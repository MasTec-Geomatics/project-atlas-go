# 0016 — Identity provider and application authorization

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Clerk is the temporary sign-in provider while corporate Okta access remains pending.

## Decision Drivers

Keep business permissions under Atlas ownership and support provider replacement.

## Considered Options

Provider-owned business roles bind authorization to the vendor. Atlas-managed roles keep policy close to application data.

## Decision

Use Clerk temporarily and plan eventual Okta integration. Verify identity at the API using issuer, audience and published signing keys. Maintain application roles and permissions in Atlas.

## Positive Consequences

Provider changes can be confined to identity boundaries.

## Negative Consequences

Account linkage and migration need explicit handling across providers.

## Risks and Mitigations

Centralize verification, enforce authorization on the server and plan identity mapping before switching issuers. Test least-privilege access.

## Implementation Constraints

Keep frontend identity-provider calls behind a boundary. Preserve the DBML role relations and define detailed role policies during feature design.

## Proposed amendment

On owner approval of [ADR 0028](0028-centralized-identity-and-access-management.md), the following change applies. Replace the original DBML role relations with one employee identity, verified issuer and subject links and configurable permissions. Keep Clerk and the planned Okta transition.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0012-authentication.md`
