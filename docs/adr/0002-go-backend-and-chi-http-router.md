# 0002 — Go backend and Chi HTTP router

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Approval** — Project owner confirmed prior acceptance in the functional parity assignment. The original decision date was not supplied.

## Context

Go is the established implementation language for the new API. The Python API remains the behavioral reference.

## Decision Drivers

Favor standard Go interfaces, isolated business rules, cancellation and low operational overhead.

## Considered Options

Chi adds routing and middleware over standard HTTP interfaces. The standard router alone reduces dependencies. A full framework expands the application surface.

## Decision

Use Go and Chi for HTTP routing and middleware. Keep validation and authorization at the API boundary and domain rules outside handlers.

## Positive Consequences

Standard HTTP interfaces make handlers and middleware easy to exercise in tests.

## Negative Consequences

Transport behavior and errors must be re-established explicitly when leaving FastAPI.

## Risks and Mitigations

Use contract tests and compatibility fixtures for existing clients. Propagate request context and sanitize errors.

## Implementation Constraints

Use structured logging through `log/slog`, Go testing and graceful shutdown. See the index for proposed HTTP operational conventions.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0002-fastapi-backend.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0014-backend-core-conventions.md`
