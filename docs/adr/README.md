# Architecture decision records

An ADR records a significant architectural choice, its alternatives, and its consequences. [Architecture](../architecture.md) describes how the decisions fit together. [Template](template.md)

## Decision index

Dates in ADR headers record when the foundation documentation was written. The decision-date column records a known approval or rejection date in this repository. A dash indicates that no such date was established.

| ADR | Title | Status | Decision date | Description |
| --- | --- | --- | --- | --- |
| 0001 | [Modular monorepo architecture](0001-modular-monorepo-architecture.md) | Accepted | — | Use a domain-oriented modular monolith in a single repository |
| 0002 | [Go backend and Chi HTTP router](0002-go-backend-and-chi-http-router.md) | Accepted | — | Use Go and Chi for HTTP routing and middleware |
| 0003 | [React and TypeScript frontend](0003-react-and-typescript-frontend.md) | Accepted | — | Retain the verified React stack and established mapping and viewer choices. |
| 0004 | [PostgreSQL and PostGIS data architecture](0004-postgresql-and-postgis-data-architecture.md) | Accepted | — | Use PostgreSQL with PostGIS and retain the separate `atlas` and `reference` databases, pools and migration histories |
| 0005 | [SQL-first database access and migrations](0005-sql-first-database-access-and-migrations.md) | Accepted | — | Use pgx, sqlc and Goose for the SQL-first data layer. |
| 0006 | [OpenAPI contracts and code generation](0006-openapi-contracts-and-code-generation.md) | Accepted | — | Version API paths and generate Orval clients and oapi-codegen interfaces from a checked-in OpenAPI contract. |
| 0007 | [Independent background processing](0007-independent-background-processing.md) | Accepted | — | Run durable PostgreSQL-backed River jobs in independent Go workers |
| 0008 | [Docker and Docker Compose](0008-docker-and-docker-compose.md) | Accepted | — | Use Docker and Docker Compose for local infrastructure and initial deployments |
| 0009 | [Doppler configuration and secrets management](0009-doppler-configuration-and-secrets-management.md) | Accepted | — | Use Doppler to supply environment-specific configuration and secrets at runtime |
| 0010 | [Native dependency management and Just](0010-native-dependency-management-and-just.md) | Accepted | — | As amended by [0027](0027-agent-development.md), use mise for provisioning, Go Modules in `api/`, Bun and the applicable Node.js runtime in `web/`, uv for approved Python components and Cargo for approved Rust components |
| 0011 | [Traefik ingress and same-origin routing](0011-traefik-ingress-and-same-origin-routing.md) | Accepted | — | Use Traefik to route `/api/*` to the API and app routes to the frontend under one browser origin |
| 0012 | [Blue/green deployment strategy](0012-blue-green-deployment-strategy.md) | Accepted | — | Stage the candidate frontend and API, verify readiness and compatibility, and switch traffic using Traefik |
| 0013 | [QGIS as primary spatial editing environment](0013-qgis-as-primary-spatial-editing-environment.md) | Accepted | — | Use QGIS for desktop analysis, authorized operational edits and quality control |
| 0014 | [Enterprise integrations and data ownership](0014-enterprise-integrations-and-data-ownership.md) | Accepted | — | Keep Procore authoritative for corporate projects and collaboration |
| 0015 | [Controlled deliverable release and WIP isolation](0015-controlled-deliverable-release-and-wip-isolation.md) | Accepted | — | Preserve WIP, Internal Review, Approved, Published and Superseded or Archived states |
| 0016 | [Identity provider and application authorization](0016-identity-provider-and-application-authorization.md) | Accepted | — | Use Clerk temporarily and plan eventual Okta integration |
| 0017 | [Reference database architecture](0017-reference-database-architecture.md) | Accepted | — | Preserve state-slice publication and define the logical registry and provenance model in `reference` |
| 0018 | [Reference data ingestion and transactional publication](0018-reference-data-ingestion-and-transactional-publication.md) | Accepted | — | Separate acquisition, transformation, staging and validation from transactional publication |
| 0019 | [Read-only reference database access](0019-read-only-reference-database-access.md) | Accepted | — | Use direct QGIS connections to `reference` with certificate and hostname verification |
| 0020 | [Geospatial file and object storage](0020-geospatial-file-and-object-storage.md) | Accepted | — | Persist reusable acquisition artifacts alongside the large spatial asset architecture |

| 0021 | [Configuration-driven ETL and provider adapters](0021-configuration-driven-etl-and-provider-adapters.md) | Accepted | 2026-12-11 | Reuse provider adapters and compose stages from database-driven configuration |
| 0022 | [Provider communication, rate limiting and failure recovery](0022-provider-communication-rate-limiting-and-failure-recovery.md) | Accepted | 2026-12-11 | Control supported HTTP acquisition in Go under shared provider policies |
| 0023 | [Observability, structured logging and distributed tracing](0023-observability-structured-logging-and-distributed-tracing.md) | Accepted | 2026-12-11 | Instrument the foundation and centralize logs, metrics and traces |
| 0024 | [Dataset validation and schema management](0024-dataset-validation-and-schema-management.md) | Accepted | 2026-12-11 | Gate publication on data quality and support source-native or normalized schemas |
| 0025 | [Source lifecycle, health monitoring and scheduling](0025-source-lifecycle-health-monitoring-and-scheduling.md) | Accepted | 2026-12-11 | Manage source lifecycle and authorize scheduled refresh separately from monitoring |
| 0026 | [Reference administration, security and configuration auditing](0026-reference-administration-security-and-configuration-auditing.md) | Accepted | 2026-12-11 | Enforce RBAC and audit source revisions and administrative actions |
| 0027 | [Local development and agent isolation](0027-agent-development.md) | Accepted | 2026-12-14 | Amend ADR 0010 for mise and gofumpt and isolate local development roles |
| 0028 | [Centralized Identity and Access Management](0028-centralized-identity-and-access-management.md) | Proposed | — | Amend 0016, 0019 and 0026 for employee identity, dynamic permissions and delegated PostgreSQL administration |

ADRs 0007, 0017, 0018 and 0020 record their project owner-approved amendments dated 2026-12-11. See the [open-decisions register](../open-decisions.md) for implementation choices still pending.

## Lifecycle

1. Add a Proposed ADR with the next available number. Include the context, options, risks, implementation constraints and related decisions. Add it to the index.
2. Record reviewer approval before marking a proposal Accepted. Record the decision date and deciders when known. Use Rejected when an explicit decision declines a proposal.
3. Use Deprecated when a decision is being retired without an accepted replacement. To replace an accepted decision, write and approve a new ADR, link both records and mark the old one Superseded. Preserve its number and reasoning.
4. Update the index and affected architecture or contributor guidance when status changes. Acceptance establishes a design decision. Implementation status belongs in the appropriate implementation documentation.

## Original decision coverage

These numbers refer to the original Project-Atlas checkout at `d3d4764`. The original ADRs retain their own lifecycle. The mapping records continuity and changes for the independent Go implementation.

| Original ADRs | Go treatment |
| --- | --- |
| 0001 PostgreSQL/PostGIS, 0015 database conventions | 0004, 0005 and 0020 retain the database design and storage boundaries. SQL-first tooling replaces ORM and Alembic conventions. |
| 0002 FastAPI, 0014 backend core | 0002 accepts Go and Chi and preserves domain separation and logging requirements. See the HTTP operational conventions proposal below. |
| 0003 Vue, 0005 Potree, 0011 web maps, 0024 React | 0003 carries forward React, which already superseded Vue, plus map and viewer decisions. |
| 0004 QGIS, 0023 shared styles | 0013 and 0019 preserve desktop editing, published layers and shared QGIS styles. |
| 0006 modular architecture | 0001 preserves modularity and defines shared Go module and process boundaries. |
| 0007 Python background workers | 0007 retains independent execution and adopts PostgreSQL-backed River for Go workers. |
| 0008 Podman, 0013 same origin | 0008 and 0011 use Docker Compose and Traefik while preserving same-origin routing and portability. |
| 0009 enterprise ownership, 0010 controlled release, 0012 authentication | 0014–0016 preserve ownership, restricted WIP, approval and identity boundaries. |
| 0016 Python tooling | 0010 adopts component-native tooling, keeps Just, and reserves uv for approved Python components. |
| 0017 reference database, 0018 loader, 0021 state boundaries | 0017, 0018 and 0020 preserve reference design and ingestion behavior. 0021–0026 define the configuration, acquisition, operational and security extensions. |
| 0019 reference access, Python ADR 0022 login management | Go ADR 0019 preserves individual database grants. Upon owner approval, [Go ADR 0028](0028-centralized-identity-and-access-management.md) supersedes its unresolved delegated login requirement. [Go ADR 0022](0022-provider-communication-rate-limiting-and-failure-recovery.md) covers provider communication. |
| 0020 API versioning | 0006 preserves versioned URLs and stable operation IDs while moving to a checked-in specification. |

### Additional ADR proposals

- **HTTP operational conventions.** Carry forward request correlation with `X-Request-ID`, redacted JSON errors and structured logs. Specify the liveness/readiness split and reconcile `/api/ready` with the original versioning rule before adding a route. Follow ADR 0023 for accepted observability requirements. Original ADR 0014.

The project owner confirmed prior acceptance of Go, Chi, pgx, sqlc, Goose, OpenAPI, oapi-codegen and Orval in the functional parity assignment. Original acceptance dates were not supplied. See [open decisions](../open-decisions.md) for delegated work and production prerequisites.
