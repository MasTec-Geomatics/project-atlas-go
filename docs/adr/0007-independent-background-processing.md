# 0007 — Independent background processing

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Amended** — 2026-12-11 (project owner approval in the ETL architecture brief)

## Context

The original ADR calls for independent workers, but the Python loader runs through FastAPI background tasks and startup recovery.

## Decision Drivers

Long-running work needs durable state, explicit ownership and release isolation.

## Considered Options

API-owned tasks tie execution to API uptime. Independent processes with a durable PostgreSQL queue isolate lifecycles and support transactional enqueue.

## Decision

Use River backed by PostgreSQL for durable job execution in independent Go worker processes. The API validates submissions and reports persistent execution state. Use transactional job submission where the job and application writes share a database transaction. If placement prevents a common transaction, require a recoverable submission protocol before accepting work. Use versioned job payloads and explicit execution ownership.

River manages execution infrastructure. Atlas owns ingestion history, progress, provenance, validation and publication outcomes.

## Positive Consequences

API restarts and web rollbacks can proceed independently of workers.

## Negative Consequences

Workers add coordination and compatibility obligations.

## Risks and Mitigations

Require duplicate-execution protection, bounded retries, cancellation, deadlines, idempotency where possible, stale-owner recovery and graceful shutdown. Treat ambiguous outcomes as unverified until reconciled.

## Implementation Constraints

Enforce shared provider concurrency and request-rate budgets across worker instances under [ADR 0022](0022-provider-communication-rate-limiting-and-failure-recovery.md). Recover only abandoned work. Worker shutdown must stop claims and allow work to drain or recover safely. Keep worker deployments independent and ensure overlapping application and worker releases can handle queued and in-flight payload versions and shared schema changes.

Implementation begins in the durable execution phase. River edition, database placement, queue topology and worker allocation remain [open](../open-decisions.md).

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0007-independent-python-background-workers.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0018-reference-data-loading.md`
