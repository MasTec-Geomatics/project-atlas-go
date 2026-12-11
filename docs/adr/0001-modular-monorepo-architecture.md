# 0001 — Modular monorepo architecture

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Atlas needs to coordinate contracts and domain changes while deploying its components independently.

## Decision Drivers

Keep domain logic cohesive and release boundaries explicit for a small team.

## Considered Options

A single full-stack process couples releases. Per-domain services require distributed coordination and data ownership.

## Decision

Use a domain-oriented modular monolith in a single repository. The API and Go workers share a Go module in `api/` and build separate executables. The frontend is an independent project in `web/`.

## Positive Consequences

Domain and contract changes can be reviewed together.

## Negative Consequences

Shared packages can couple otherwise independent releases.

## Risks and Mitigations

Keep transport and process startup outside domain logic. Exercise version compatibility across process boundaries.

## Implementation Constraints

Keep application components independently buildable and deployable. Keep the Python repository and its history independent.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0006-modular-architecture-and-replaceable-components.md`
