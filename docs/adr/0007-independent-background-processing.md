# 0007 — Independent background processing

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

The original ADR calls for independent workers, but the Python loader runs through FastAPI background tasks and startup recovery.

## Decision Drivers

Long-running work needs durable state, explicit ownership and release isolation.

## Considered Options

API-owned tasks are easy to start but tied to API uptime. Independent processes isolate resource use and lifecycles.

## Decision

Execute long-running work in independent Go workers. The API validates requests and reports durable state. Define explicit, versioned job payloads and ownership.

## Positive Consequences

API restarts and web rollbacks can proceed independently of workers.

## Negative Consequences

Workers add coordination and compatibility obligations.

## Risks and Mitigations

Require duplicate-execution protection, bounded retries, cancellation, deadlines, idempotency where possible, stale-owner recovery and graceful shutdown. Treat ambiguous outcomes as unverified until reconciled.

## Implementation Constraints

Defer durable queue and scheduling implementations. Do not add queue tables through the foundation. Worker startup must not treat another live worker's jobs as abandoned.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0007-independent-python-background-workers.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0018-reference-data-loading.md`
