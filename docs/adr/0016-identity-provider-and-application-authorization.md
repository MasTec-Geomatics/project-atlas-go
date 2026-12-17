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

Keep frontend identity-provider calls behind a boundary.

## Application access

Keep Clerk behind replaceable browser and API adapters. The Go API resolves the verified issuer and subject to an active Atlas user and checks current application permissions on every protected request. Users can hold multiple roles, each with explicit permissions. Only a full administrator can use the [access administration page](../application-rbac.md). Application roles confer no PostgreSQL login or database role.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0012-authentication.md`
