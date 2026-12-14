# 0005 — SQL-first database access and migrations

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Approval** — Project owner confirmed prior acceptance in the functional parity assignment. The original decision date was not supplied.

## Context

The Go implementation requires explicit SQL for static queries and dynamic PostGIS ingestion.

## Decision Drivers

Preserve database semantics and reviewable schema changes without ORM coupling.

## Considered Options

Handwritten queries alone avoid generation. sqlc adds static typing. An ORM obscures specialized SQL and conflicts with the SQL-first constraint.

## Decision

Keep SQL-first access. Use pgx for connectivity and dynamic SQL, sqlc for static queries and Goose for SQL migrations, replacing psycopg, SQLAlchemy, GeoAlchemy2 and Alembic for the Go implementation.

## Positive Consequences

Migration review exposes DDL, ownership and grants, and generated queries expose typed call sites.

## Negative Consequences

Dynamic SQL still requires explicit safety and transactional review. Migration tooling changes do not establish a baseline for an existing database.

## Risks and Mitigations

Bind values, validate and quote identifiers, and exercise PostgreSQL/PostGIS in Testcontainers. Review a baseline and migration ownership before any adoption of an existing database.

## Implementation Constraints

Keep database-specific histories, append migrations, preserve existing constraint names where contractual and use expand/contract releases. An ORM requires a new approved decision.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0015-database-conventions.md`
- Original Project-Atlas at `d3d4764`, `api/alembic.ini` and `api/migrations_reference/versions/`.
