# 0012 — Blue/green deployment strategy

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Frontend and API rollouts need a rapid traffic rollback while preserving data.

## Decision Drivers

Keep public URLs stable and protect clients and workers during overlapping versions.

## Considered Options

An in-place replacement has fewer resources but slower rollback. Blue/green provides independently verifiable release slots.

## Decision

Stage the candidate frontend and API, verify readiness and compatibility, and switch traffic using Traefik. Retain the prior pair for traffic rollback.

The [production procedure](../../deploy/production/README.md) requires a protected authorization run plus an owner-signed action for each change. Switch both targets only after smoke checks and separate approval. Keep the previous slot and browser assets available. Roll back traffic independently of worker recovery and leave compatible migrations in place.

## Positive Consequences

A failed application release can be routed away quickly.

## Negative Consequences

Parallel releases use additional capacity and share persistent data.

## Risks and Mitigations

Use additive migrations first, verify both slots and workers against shared contracts and schemas, and defer destructive cleanup until the rollback window closes.

## Implementation Constraints

Keep API and frontend artifacts independently buildable. Release workers independently with compatible contracts and explicit draining. Traffic rollback leaves committed data and compatible migrations in place.

## References

- [Architecture](../architecture.md)
