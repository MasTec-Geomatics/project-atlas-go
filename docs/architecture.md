# Project Atlas architecture

This page describes the target system. See [implementation status](implementation-status.md) for delivered behavior. The independent Python repository supplies behavioral evidence for the reimplementation. See the [README](../README.md) for product scope, the [ADR index](adr/README.md) for decision status, and the [contribution guide](../CONTRIBUTING.md) for development standards.

## System context and logical architecture

Geomatics uses Atlas to manage projects, assign and claim tasks, report progress and blockers, maintain survey and CAD standards, and review releases. Risk Management and Estimating use published reference layers for screening. QGIS remains the desktop editing, analysis and quality-control environment.

```mermaid
flowchart LR
    Staff["Geomatics and authorized portal users"] --> Web["React frontend"]
    Web -->|"Same-origin HTTP"| API["Go API"]
    Web -->|"Sign-in"| IdP["Clerk, then Okta"]
    API -->|"Verify identity"| IdP
    API --> Atlas[("atlas")]
    API --> Reference[("reference")]
    API <-->|"Versioned jobs and status"| Jobs[("River backed by PostgreSQL")]
    Worker["Independent Go workers"] <-->|"Claim and report"| Jobs
    Worker --> Atlas
    Worker --> Reference
    Worker -->|"Provider adapters"| Providers["GIS data providers"]
    Worker --> Assets["Restricted file or object storage"]
    Worker --> Corporate["Approved enterprise interfaces"]
    API --> Assets
    Corporate --- Procore["Procore"]
    Corporate --- BI["Power BI"]
    Corporate --- Autodesk["Autodesk Docs"]
    QGIS["QGIS"] -->|"Published layers over verified TLS"| Reference
    QGIS -->|"Authorized operational edits"| Atlas
```

River provides persistent job execution. See the [open-decisions register](open-decisions.md) for database placement, queue topology and other unresolved implementation choices.

### Application boundaries

- **Web** owns presentation, navigation, mapping and browser-only state. TanStack Query manages server state and Orval supplies typed HTTP calls. [Frontend decision](adr/0003-react-and-typescript-frontend.md)
- **API** is a modular monolith with domains for projects, tasks, users and permissions, reference, survey and standards, datasets, deliverables and integrations. Transport and application rules have distinct responsibilities. The API validates inputs, enforces permissions and reports background job status. [Monorepo decision](adr/0001-modular-monorepo-architecture.md)
- **Workers** share the Go module and reusable domain logic with the API. Each executable has its own process lifetime, dependencies, credentials and resource limits. River handles durable execution, and Atlas owns domain history and outcomes. [Background processing decision](adr/0007-independent-background-processing.md)

A version-controlled OpenAPI specification drives Go interfaces through oapi-codegen and TypeScript clients through Orval. The Go API uses Chi, and the SQL-first data layer uses pgx, sqlc and Goose. Preserve published methods, paths, payloads, status codes, streaming behavior and operation IDs where consumers rely on them. Business paths use `/api/v1` and process health remains at `/api/health`. Compatibility applies both at cutover and during overlapping releases. [Contract decision](adr/0006-openapi-contracts-and-code-generation.md)

### Identity, authorization and enterprise ownership

Clerk provides temporary sign-in. Okta integration depends on corporate availability. The API verifies identity and resolves Atlas roles for each protected action. PostgreSQL grants and storage access enforce the corresponding data boundaries, including for authorized direct QGIS use. The reviewed Python routes have no implemented Atlas identity or role enforcement to carry over. [Identity decision](adr/0016-identity-provider-and-application-authorization.md)

### Approved IAM data model

[ADR 0028](adr/0028-centralized-identity-and-access-management.md) and the [transition plan](iam-roadmap.md) separate current behavior from the approved target. The [Phase 3 implementation](identity-foundation.md) stores employees, exact external identity bindings, a permanent bootstrap seal and audit events. The [Phase 4 authorizer](application-rbac.md) consults current employee assignments and explicit permissions on non-retired roles. Legacy grants are migration evidence only. The [administration API](iam-administration.md) uses a dedicated restricted Atlas pool for employee decisions, enrollment proof and durable suspension intent. The ordinary Atlas pool retains authorization lookups and denial recording only. The [isolated IAM worker](iam-database.md) reconciles intents against reference-side receipts and catalog evidence. The original `operations.users` and role tables were design sketches. Do not create a second employee store.

| Authority | Relationships and integrity |
| --- | --- |
| `atlas_auth.users` | One permanent employee ID. Tasks, reviews, attribution and assignments use that same key. Zero or more external identities per employee, each issuer and subject pair unique even after retirement. |
| Application policy | Two many-to-many relations connect employees to roles and roles to code-defined permissions. Composite keys prevent duplication. Remove current edges on revocation, retain audit history and invalidate assignments on retirement. Derive effective access on demand. |
| Database intent | At most one account per employee and cluster. A current grant references a migration-controlled approved group. No edge from application roles. PostgreSQL catalogs determine actual access. Target-side bindings and operation receipts protect against renamed or recreated logins. |
| [Transaction approval](iam-control.md#independent-authorization) | Separate API and worker approval logins attest a single transaction. Atlas protects the command binding and its originating decision independently of the mutable execution record. Dispatch verifies both. |
| Operations and audit | Durable operations track external work. Append-only IAM events record decisions and outcomes. Keep direct database actor names and historical snapshots independently of current grants. |

The [DBML](atlas-db.dbml) models logical relationships. In forward migrations enforce checked states, nonblank identifiers, valid operation targets and actor kinds, unique keys, indexed foreign keys and restrictive deletion. Keep cluster identities and reference-side audit correlation independent of cross-database joins.

Procore owns corporate project records and collaboration. Atlas owns Geomatics tasks, status, assignments, standards, reviews and release history. A manager may assign a task or make it eligible for self-claim. Claims must be atomic. Sync only authorized corporate metadata using stable source identifiers. Power BI consumes approved data or exposes authorized reports. Autodesk Docs provides authorized access to CAD documents. Clarify API availability, approval, credentials and permitted data flows before enabling any corporate interface. [Enterprise integrations](adr/0014-enterprise-integrations-and-data-ownership.md)

WIP access is restricted in the application, database and underlying storage. An authorized reviewer approves a specific revision, and an authorized publisher transfers that snapshot to its designated Procore destination. Rejection retains the reviewed revision and notes. Publication success is recorded independently of approval, including destination and content identity. [Controlled release](adr/0015-controlled-deliverable-release-and-wip-isolation.md)

## Data and geospatial processing

Use PostgreSQL/PostGIS with separate pools, migrations and grants for both databases.

| Database | Ownership and access |
| --- | --- |
| `atlas` | The `atlas_auth`, `operations`, `gis`, `standards` and `audit` schemas hold Atlas-owned operational records, survey data, coordinate profiles and point codes, and audit history. Database auditing covers application changes and authorized direct edits. |
| `reference` | Subject schemas hold published public and licensed layers. The database also owns staging, source definitions, provenance and load history. QGIS readers use individual PostgreSQL logins with read-only grants and verified TLS. |

Where useful, both databases can share a PostgreSQL instance. Separate connection pools retain each database's own security and migration boundary. Avoid cross-database write invariants and budget shared server connections across components. Preserve the input CRS, datum and units and validate transformations. Reference layers use WGS84 for publication. Survey and measurement workflows retain their required precision and use appropriate CRS or geography operations. [Database design decision](adr/0004-postgresql-and-postgis-data-architecture.md) · [Reference access decision](adr/0019-read-only-reference-database-access.md)

Large imagery, raster and point-cloud assets live in file or object storage. PostgreSQL tracks asset location, footprint and metadata. Preserve Cloud Optimized GeoTIFFs for reference elevation data where applicable. GDAL/OGR handles spatial conversion and staging, PostGIS handles database spatial operations, and PDAL may be used for point-cloud processing. Benchmark representative inputs before attributing performance gains to Go orchestration. [Geospatial storage decision](adr/0020-geospatial-file-and-object-storage.md)

### Reference ingestion and publication

Atlas will use a configuration-driven ETL platform for authoritative federal, state, regional, county and licensed datasets across the contiguous United States. The [reference model](adr/0017-reference-database-architecture.md) defines the registry and state-selection rules. [Provider adapters](adr/0021-configuration-driven-etl-and-provider-adapters.md) resolve supported source configurations into stage inputs. [Provider policy](adr/0022-provider-communication-rate-limiting-and-failure-recovery.md) governs native Go HTTP acquisition before spatial processing.

```mermaid
flowchart LR
    Admin["React administration"] --> API["Go API"]
    API <-->|"Manage revisions and report runs"| Registry[("Reference source configuration registry")]
    API -->|"Submit versioned jobs"| Jobs[("River backed by PostgreSQL")]
    Jobs -->|"Claim jobs"| Worker["Independent Go ETL workers"]
    Worker --> Adapter["Reusable provider adapters"]
    Adapter <-->|"Go-controlled acquisition"| Providers["External sources"]
    Adapter -->|"Persist or reuse verified inputs"| Artifact[("Persistent acquisition artifacts")]
    Artifact --> GDAL["GDAL/OGR spatial processing"]
    GDAL --> Stage[("PostGIS staging")]
    Stage --> Gate["Validation gate"]
    Gate -->|"Pass"| Publish["Transactional state-slice publication"]
    Publish --> Published[("Published reference layers and views")]
    Published -->|"Read-only over verified TLS"| QGIS["Individual QGIS readers"]
```

The following sequence depicts the target behavior. The job store's physical placement is open. Job and run persistence must be coordinated before acceptance under [ADR 0007](adr/0007-independent-background-processing.md). The authoritative publication outcome commits inside the reference database transaction under [ADR 0018](adr/0018-reference-data-ingestion-and-transactional-publication.md).

```mermaid
sequenceDiagram
    actor Admin as Administrator
    participant API as Go API
    participant Ref as Reference registry and run history
    participant River as River and PostgreSQL
    participant Worker as Go ETL worker
    participant Store as Acquisition artifact storage
    participant DB as PostGIS in the reference database
    Admin->>API: Submit a load
    API->>API: Validate complete request and permissions
    alt Invalid or conflicting request
        API-->>Admin: Reject request
    else Valid request
        API->>Ref: Resolve effective sources and persist run snapshot
        API->>River: Persist job coordinated with run records
        API-->>Admin: Accept with run identifiers
        Worker->>River: Claim durable job
        Worker->>Ref: Read immutable run snapshot
        Worker->>Worker: Enforce shared policy and acquire through adapter if needed
        Worker->>Store: Persist newly acquired or read existing artifact
        Worker->>Worker: Verify completeness and artifact integrity
        alt Acquisition or verification fails
            Worker->>Ref: Record failure and preserve previous slice
        else Verified artifact
            Worker->>DB: Transform with GDAL/OGR and stage in PostGIS
            Worker->>Worker: Evaluate validation gate
            alt Transformation, staging or validation fails
                Worker->>Ref: Record failure and preserve previous slice
            else Validation passes
                Worker->>DB: Commit state slice, views, provenance and outcome atomically
                alt Commit confirmed
                    Worker->>Ref: Report committed execution outcome
                else Rollback confirmed
                    Worker->>Ref: Record outcome and preserve previous slice
                else Commit outcome uncertain
                    Worker->>DB: Reconcile against authoritative publication outcome
                    Worker->>Ref: Report verified outcome or retain unresolved status
                end
            end
        end
        Note over Worker,Ref: Persist stage progress throughout execution
        Admin->>API: Query progress and diagnostics during or after execution
        API->>Ref: Read run and stage outcomes
        API-->>Admin: Status, diagnostics and authorized Grafana links
    end
```

Retain the batch `POST /api/v1/reference/loads` compatibility baseline. The Python API validates the entire batch before acceptance, records queued runs before returning `202` and uses `422` for invalid batches, conflicting modes or active duplicates. Preserve run cancellation and the source-check newline-delimited JSON stream where clients depend on it. Federal-only success replaces the selected state's rows even if they previously came from a state provider. Readers retain access to the prior committed slice through failed acquisition or validation and confirmed publication rollback.

Reuse verified acquisition artifacts across recovery attempts under the [artifact lifecycle](adr/0020-geospatial-file-and-object-storage.md). Apply [validation and schema policies](adr/0024-dataset-validation-and-schema-management.md) before replacing a state slice. [Source lifecycle](adr/0025-source-lifecycle-health-monitoring-and-scheduling.md) governs monitoring and authorized refresh. [Reference administration](adr/0026-reference-administration-security-and-configuration-auditing.md) governs web control, RBAC and auditing.

### Observability

Start instrumentation with the application foundation and deliver it with each subsystem. [ADR 0023](adr/0023-observability-structured-logging-and-distributed-tracing.md) owns telemetry, dashboard and investigation requirements. Atlas persists execution progress and provenance and provides authorized correlation links for detailed investigation.

```mermaid
flowchart LR
    API["Go API"] --> OTel["OpenTelemetry instrumentation"]
    Workers["Independent Go workers"] --> OTel
    API --> Logs["Structured JSON application logs via log/slog"]
    Workers --> Logs
    API -. "Correlation context through River jobs" .-> Workers
    OTel --> Alloy["Grafana Alloy"]
    Logs --> Alloy
    Infra["Infrastructure and database telemetry"] --> Alloy
    Alloy --> Loki[("Grafana Loki")]
    Alloy --> Prom[("Prometheus")]
    Alloy --> Tempo[("Grafana Tempo")]
    Loki --> Grafana["Grafana dashboards and investigation"]
    Prom --> Grafana
    Tempo --> Grafana
    Web["Authorized Atlas administration"] -->|"Run status and correlation context"| API
    Web -. "Authorized links to correlated logs and traces" .-> Grafana
```

### Database design evidence

The [Atlas DBML](atlas-db.dbml) updates the historical snapshot at `d3d4764` with the approved Go IAM model and related employee references. The [reference DBML](reference-db.dbml) remains a historical snapshot. The initial Go physical schema is defined by the [Goose migrations](../api/internal/migrations). The accepted logical target, including its entities and relationships, is in [ADR 0017](adr/0017-reference-database-architecture.md). Except for explicit Go references, ADR numbers in those files refer to the original repository. The original migrations are authoritative for migrated schema. Loader-created objects are evidenced separately by the source and tests. Review both before authoring a Go migration baseline.

| Area | Verified difference or limitation |
| --- | --- |
| Operational schema | The original `api/migrations/` has an Alembic environment but no tracked versions. The Atlas DBML specifies a design for identities, tasks, deliverables, GIS, standards and audit, with no migrated operational schema to compare at this revision. |
| Reference sources | The DBML specifies a unique `(layer, state)` with one federal source and a required `field_mapping`. Migration `2b65b1608073` uses a nonunique index, supports multiple sources, includes optional `file_name` and allows `share` alongside `file` and `service`. The migrated table has no `field_mapping` column. The loader retains provider columns and prefixes fields that collide with reserved framework names. |
| Load status | The DBML lists running, succeeded and failed. Migration `3c4c45f04d7e` also allows queued and canceled. |
| Layer tables and views | The DBML depicts subject layer columns and indexes. The loader creates publication tables and state views and adds provider columns at runtime. New tables use an identity, a required state, generic EPSG:4326 geometry, a state index and a GiST index. The historical DBML includes narrower geometry types and layer-specific uniqueness rules that this runtime creation path does not generally install. Alembic establishes schemas, grants, bookkeeping, layer styles and raster metadata. The source catalog seeds layers beyond the DBML examples. Runtime layer layouts cannot be verified solely from migration files. |
| Access scope | Original reference migrations also grant readers access to bookkeeping tables and schema usage in staging. They grant broad DML to maintainers on subject schemas. The Go target requires least-privilege access to published data. Review grants before any compatibility baseline, preserving explicit maintainer style access and documenting any intentional changes. |
| Source fingerprints and historical provenance | Revisions `2d738f74cc39` and `41b8ac9e6d30` add source signatures to runs and checks, `53cae0c14fb7` adds retrieval-only comparison and translates verifiable stored signatures, and `79a3bf15c84e` records installed version information for checks. Historical signatures provide retrieval-equivalence evidence. Full historical configuration is available only where separately recorded. The target links immutable run snapshots, stage inputs and outputs, and publication provenance. Preserve verified history and identify legacy gaps during migration. |

The Go baseline must reconcile the historical designs, migrated schema and objects generated by the Python loader. The initial reference migration adds `atlas_etl` and `atlas_jobs` alongside inherited objects. It records providers, datasets, source revisions, execution state, stage attempts and verified artifact references. The reference migration test verifies an inherited state view, its geometry and an inherited source row remain intact. Production grants, dynamic published attributes and view generation require further implementation and rehearsal.

## Deployment architecture

```mermaid
flowchart TB
    Browser["Browser"] --> Ingress["Traefik"]
    External["Authorized external demo access"] --> Tunnel["Pangolin / Newt"]
    Tunnel --> Ingress
    subgraph Env["One environment"]
        subgraph Slots["Blue/green application release boundary"]
            Blue["Blue web and API services"]
            Green["Green web and API services"]
        end
        Ingress --> Blue
        Ingress -. "Inactive or candidate route" .-> Green
        Blue --> Data[("PostgreSQL/PostGIS: atlas and reference")]
        Green --> Data
        Blue --> Jobs[("Persistent River job store on PostgreSQL")]
        Green --> Jobs
        Worker["Independent Go ETL workers"] --> Jobs
        Worker --> Data
        Blue --> Assets["Persistent spatial asset storage"]
        Green --> Assets
        Worker --> Assets
        Worker --> Artifacts["Persistent acquisition artifact storage"]
        Blue --> Obs["Independent observability services"]
        Green --> Obs
        Worker --> Obs
        Obs --> Telemetry[("Persistent telemetry")]
        Data --> Obs
        Jobs --> Obs
    end
    Registry["GHCR images built by GitHub Actions"] -.-> Blue
    Registry -.-> Green
    Registry -.-> Worker
    Config["Environment-specific Doppler configuration"] -.-> Blue
    Config -.-> Green
    Config -.-> Worker
```

The diagram shows logical deployment boundaries with blue active. River database placement, storage backends and physical allocation remain open. Traefik serves frontend routes and `/api/*` under one origin and switches the frontend and API as a compatible pair. Docker Compose is the initial deployment model. Stage and verify the inactive slot prior to switching. Keep the previous pair during the rollback window. Both slots and workers must tolerate the shared schema and contracts. Deploy additive migrations first and defer destructive cleanup until old consumers have retired. Roll back traffic separately from database changes and committed jobs. [Ingress](adr/0011-traefik-ingress-and-same-origin-routing.md) · [Release strategy](adr/0012-blue-green-deployment-strategy.md)

Development, demonstration and production have separate credentials, configuration, persistence and access policies. DigitalOcean Droplets provide the current development and demonstration infrastructure context, with authorized demo access through Pangolin and Newt. A future local kind environment can exercise Kubernetes packaging. K3s remains a potential orchestration option. [Container decision](adr/0008-docker-and-docker-compose.md) · [Configuration decision](adr/0009-doppler-configuration-and-secrets-management.md)

## Open decisions

See the [open-decisions register](open-decisions.md) for dependencies and implementation blockers. The [README roadmap](../README.md#implementation-and-migration) records proposed sequencing.

## Original repository review

Evidence comes from the local Python checkout at `d3d4764`. Reviewed its README, all 24 ADRs, both DBML designs, public-data report and loader-remediation notes, both Alembic environments and the reference revisions, API startup and reference routes, loader and share implementation, backend and frontend manifests, Orval and Vite+ configuration, integration and frontend tests, container definitions, local deployment configuration and CI/release workflows. Review was limited to repository evidence.

- Original frontend ADR 0024 supersedes Vue ADR 0003 and the original README's old API client entry. The package and generation configuration use Orval. Zustand and Potree are established future choices without dependencies in the reviewed manifest. Charts and Markdown proposals from original ADR 0024 remain tentative.
- Original worker ADR 0007 requires independent execution. The implementation uses API-owned tasks and reconciles interrupted runs on startup. Preserve behavior at the boundary while moving ownership to Go workers. Do not copy startup recovery into a multi-worker deployment without execution ownership.
- The original README describes a maintainer command before the portal. The current reference routes and tests establish portal/API operation. Original ADR 0020 includes an older load path example. The reviewed implementation uses the batch `POST /api/v1/reference/loads` route. The original core ADR describes `/api/ready` and request-ID/error conventions. `api/src/app.py` currently implements `/api/health` and has no readiness route.
- Original test tooling ADR 0016 describes an adjacent test database. The reviewed API and web fixtures start disposable PostgreSQL containers. Go tests should preserve that isolation.
- The original Podman decision and existing Docker Compose database configuration coexist. Go uses Docker Compose by explicit project direction. Existing deployment topology is evidence of the previous system, and final Go production hosting is open.
- Original ADR 0017 mentions AWS S3 for elevation rasters and original ADR 0014 mentions Sentry. The Go decisions keep the physical storage provider open and adopt the observability stack in [ADR 0023](adr/0023-observability-structured-logging-and-distributed-tracing.md).
- Historical Python ADR 0022 calls for delegated database login management in Atlas. [Go ADR 0022](adr/0022-provider-communication-rate-limiting-and-failure-recovery.md) covers provider communication. [Go ADR 0028](adr/0028-centralized-identity-and-access-management.md) defines the IAM design and supersedes the unresolved delegated login requirement in Go ADR 0019. Original ADR 0023's shared QGIS styles are covered by the QGIS and reference access decisions. See the [ADR coverage and follow-up proposals](adr/README.md#original-decision-coverage).
