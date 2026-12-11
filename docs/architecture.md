# Project Atlas architecture

The Go repository is in the documentation phase. This page describes the target system. The independent Python repository supplies behavioral evidence for the reimplementation. See the [README](../README.md) for product scope, the [ADR index](adr/README.md) for decision status, and the [contribution guide](../CONTRIBUTING.md) for development standards.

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
    API <-->|"Versioned jobs and status"| Jobs["Durable processing boundary"]
    Worker["Independent Go workers"] <-->|"Claim and report"| Jobs
    Worker --> Atlas
    Worker --> Reference
    Worker -->|"GDAL / OGR"| Providers["GIS data providers"]
    Worker --> Assets["Restricted file or object storage"]
    Worker --> Corporate["Approved enterprise interfaces"]
    API --> Assets
    Corporate --- Procore["Procore"]
    Corporate --- BI["Power BI"]
    Corporate --- Autodesk["Autodesk Docs"]
    QGIS["QGIS"] -->|"Published layers over verified TLS"| Reference
    QGIS -->|"Authorized operational edits"| Atlas
```

The processing boundary denotes a contract and ownership requirement. Its persistence and scheduling design is deferred.

### Application boundaries

- **Web** owns presentation, navigation, mapping and browser-only state. TanStack Query manages server state and Orval supplies typed HTTP calls. [Frontend decision](adr/0003-react-and-typescript-frontend.md)
- **API** is a modular monolith with domains for projects, tasks, users and permissions, reference, survey and standards, datasets, deliverables and integrations. Transport and application rules have distinct responsibilities. The API validates inputs, enforces permissions and reports background job status. [Monorepo decision](adr/0001-modular-monorepo-architecture.md)
- **Workers** share the Go module and reusable domain logic with the API. Each executable has its own process lifetime, dependencies, credentials and resource limits. Jobs require persistent state, explicit execution ownership, cancellation, deadlines, bounded retries, recovery and graceful shutdown. [Background processing decision](adr/0007-independent-background-processing.md)

A version-controlled OpenAPI specification will drive both Go interfaces and TypeScript clients. Preserve published methods, paths, payloads, status codes, streaming behavior and operation IDs where consumers rely on them. Business paths use `/api/v1` and process health remains at `/api/health`. Compatibility applies both at cutover and during overlapping releases. [Contract decision](adr/0006-openapi-contracts-and-code-generation.md)

### Identity, authorization and enterprise ownership

Clerk provides temporary sign-in. Okta integration depends on corporate availability. The API verifies identity and resolves Atlas roles for each protected action. PostgreSQL grants and storage access enforce the corresponding data boundaries, including for authorized direct QGIS use. The reviewed Python routes have no implemented Atlas identity or role enforcement to carry over. [Identity decision](adr/0016-identity-provider-and-application-authorization.md)

Procore owns corporate project records and collaboration. Atlas owns Geomatics tasks, status, assignments, standards, reviews and release history. A manager may assign a task or make it eligible for self-claim. Claims must be atomic. Sync only authorized corporate metadata using stable source identifiers. Power BI consumes approved data or exposes authorized reports. Autodesk Docs provides authorized access to CAD documents. Clarify API availability, approval, credentials and permitted data flows before enabling any corporate interface. [Enterprise integrations](adr/0014-enterprise-integrations-and-data-ownership.md)

WIP access is restricted in the application, database and underlying storage. An authorized reviewer approves a specific revision, and an authorized publisher transfers that snapshot to its designated Procore destination. Rejection retains the reviewed revision and notes. Publication success is recorded independently of approval, including destination and content identity. [Controlled release](adr/0015-controlled-deliverable-release-and-wip-isolation.md)

## Data and geospatial processing

Use PostgreSQL/PostGIS with separate pools, migrations and grants for both databases.

| Database | Ownership and access |
| --- | --- |
| `atlas` | The `operations`, `gis`, `standards` and `audit` schemas hold Atlas-owned operational records, survey data, coordinate profiles and point codes, and audit history. Database auditing covers application changes and authorized direct edits. |
| `reference` | Subject schemas hold published public and licensed layers. The database also owns staging, source definitions, provenance and load history. QGIS readers use individual PostgreSQL logins with read-only grants and verified TLS. |

Where useful, both databases can share a PostgreSQL instance. Separate connection pools retain each database's own security and migration boundary. Avoid cross-database write invariants and budget shared server connections across components. Preserve the input CRS, datum and units and validate transformations. Reference layers use WGS84 for publication. Survey and measurement workflows retain their required precision and use appropriate CRS or geography operations. [Database design decision](adr/0004-postgresql-and-postgis-data-architecture.md) · [Reference access decision](adr/0019-read-only-reference-database-access.md)

Large imagery, raster and point-cloud assets live in file or object storage. PostgreSQL tracks asset location, footprint and metadata. Preserve Cloud Optimized GeoTIFFs for reference elevation data where applicable. GDAL/OGR handles spatial conversion and staging, PostGIS handles database spatial operations, and PDAL may be used for point-cloud processing. Benchmark representative inputs before attributing performance gains to Go orchestration. [Geospatial storage decision](adr/0020-geospatial-file-and-object-storage.md)

### Reference ingestion and publication

1. Preserve the batch `POST /api/v1/reference/loads` contract. Validate the complete layer/state request before accepting any of its pairs. Persist accepted runs before returning `202`. Return `422` for invalid batches, conflicting modes or active duplicates. Plan from one source snapshot. Prefer enabled state sources over federal fallback and honor explicit federal-only requests, including all-states requests. Federal-only success replaces that state's existing rows even when previously sourced from a state provider.
2. Acquire files, supported shares or GIS services under shared and per-host limits. Reuse verified cached downloads, safely extract archives, and bound retries, subprocess execution and database operations by the job deadline. Load state outlines ahead of dependent work.
3. Stage with GDAL/OGR and transform to the target CRS. Use configured filters and state clipping where needed. Validate layer names, identifiers, geometry and fields before writing. Preserve supported source attributes and add dynamic columns under publication controls. Use full-detail Census boundaries for states, counties and places. Census places can straddle county lines.
4. Serialize publication for the layer. Within one transaction, replace only the state's rows, maintain its view, and persist success and row count. Failed or canceled publication preserves the previous committed slice. Reconcile an ambiguous commit against persisted state before retrying.
5. Report queued, running, failed, canceled and successful work with progress and source lineage. Preserve run-level cancellation and the source-check endpoints’ newline-delimited JSON event stream where existing clients depend on it. Clean staging and temporary resources, retaining reusable failed-load downloads under the cache policy. Check versions separately from loads. Update notices must match the effective retrieval settings, installed version and federal-only mode. Older or unverified observations must not overwrite current results. Keep the newest outcome for each load mode visible independently.

[Ingestion decision](adr/0018-reference-data-ingestion-and-transactional-publication.md) · [State and boundary design](adr/0017-reference-database-architecture.md)

### Database design evidence

The [Atlas DBML](atlas-db.dbml) and [reference DBML](reference-db.dbml) are byte-for-byte snapshots from the original checkout at `d3d4764`. ADR numbers inside those files refer to the original repository. The original migrations are authoritative for migrated schema. Loader-created objects are evidenced separately by the source and tests. Review both before authoring a Go migration baseline.

| Area | Verified difference or limitation |
| --- | --- |
| Operational schema | The original `api/migrations/` has an Alembic environment but no tracked versions. The Atlas DBML specifies a design for identities, tasks, deliverables, GIS, standards and audit, with no migrated operational schema to compare at this revision. |
| Reference sources | The DBML specifies a unique `(layer, state)` with one federal source and a required `field_mapping`. Migration `2b65b1608073` uses a nonunique index, supports multiple sources, includes optional `file_name` and allows `share` alongside `file` and `service`. The migrated table has no `field_mapping` column. The loader retains provider columns and prefixes fields that collide with reserved framework names. |
| Load status | The DBML lists running, succeeded and failed. Migration `3c4c45f04d7e` also allows queued and canceled. |
| Layer tables and views | The DBML depicts subject layer columns and indexes. The loader creates publication tables and state views and adds provider columns at runtime. New tables use an identity, a required state, generic EPSG:4326 geometry, a state index and a GiST index. The historical DBML includes narrower geometry types and layer-specific uniqueness rules that this runtime creation path does not generally install. Alembic establishes schemas, grants, bookkeeping, layer styles and raster metadata. The source catalog seeds layers beyond the DBML examples. Runtime layer layouts cannot be verified solely from migration files. |
| Access scope | Original reference migrations also grant readers access to bookkeeping tables and schema usage in staging. They grant broad DML to maintainers on subject schemas. The Go target requires least-privilege access to published data. Review grants before any compatibility baseline, preserving explicit maintainer style access and documenting any intentional changes. |

## Physical deployment topology

```mermaid
flowchart TB
    Browser["Browser"] --> Ingress["Traefik"]
    External["Authorized external demo access"] --> Tunnel["Pangolin / Newt"]
    Tunnel --> Ingress
    subgraph Env["One environment"]
        Ingress --> Blue["Blue web and API services"]
        Ingress -. "Inactive or candidate route" .-> Green["Green web and API services"]
        Blue --> Data[("Persistent PostgreSQL / PostGIS")]
        Green --> Data
        Worker["Independently released worker services"] --> Data
        Blue --> Store["Persistent asset storage"]
        Green --> Store
        Worker --> Store
    end
    Registry["GHCR images built by GitHub Actions"] -.-> Blue
    Registry -.-> Green
    Registry -.-> Worker
    Config["Environment-specific Doppler configuration"] -.-> Blue
    Config -.-> Green
    Config -.-> Worker
```

The diagram uses blue as the active slot for illustration. Traefik serves frontend routes and `/api/*` under one origin and switches the frontend and API as a compatible pair. Docker Compose is the initial deployment model. Stage and verify the inactive slot prior to switching. Keep the previous pair during the rollback window. Both slots and workers must tolerate the shared schema and contracts. Deploy additive migrations first and defer destructive cleanup until old consumers have retired. Roll back traffic separately from database changes and committed jobs. [Ingress](adr/0011-traefik-ingress-and-same-origin-routing.md) · [Release strategy](adr/0012-blue-green-deployment-strategy.md)

Development, demonstration and production have separate credentials, configuration, persistence and access policies. DigitalOcean Droplets provide the current development and demonstration infrastructure context, with authorized demo access through Pangolin and Newt. A future local kind environment can exercise Kubernetes packaging. K3s remains a potential orchestration option. [Container decision](adr/0008-docker-and-docker-compose.md) · [Configuration decision](adr/0009-doppler-configuration-and-secrets-management.md)

## Deferred decisions and extension points

| Open decision | Evidence needed |
| --- | --- |
| Durable background job queue | Ownership, recovery and delivery semantics under crashes and overlapping deployments. |
| Job scheduling implementation | Required cadence, run overlap and missed-run behavior. Preserve independent source checks and validate the inherited weekly cadence. |
| Vector tile serving | Layer size, query patterns and rendering latency. |
| Raster tile serving | Access restrictions, COG workflows and representative display latency. |
| Final production hosting | Approved networks, data residency, availability, support and recovery requirements. |
| Production Kubernetes adoption | Scale and operational needs that justify the added complexity. |
| Specialized Python processing | A specific geospatial or scientific capability and representative evaluation. |
| Object storage provider | Corporate approvals, lifecycle, asset access and migration costs. |
| Production observability and monitoring | Service objectives, data retention, redaction, incident ownership and approved platforms. |
| Enterprise integration permissions and API availability | Designated owners, authorized scopes and supported Procore, Power BI, Autodesk Docs and Okta interfaces. |

## Original repository review

Evidence comes from the local Python checkout at `d3d4764`. Reviewed its README, all 24 ADRs, both DBML designs, public-data report and loader-remediation notes, both Alembic environments and the reference revisions, API startup and reference routes, loader and share implementation, backend and frontend manifests, Orval and Vite+ configuration, integration and frontend tests, container definitions, local deployment configuration and CI/release workflows. Review was limited to repository evidence.

- Original frontend ADR 0024 supersedes Vue ADR 0003 and the original README's old API client entry. The package and generation configuration use Orval. Zustand and Potree are established future choices without dependencies in the reviewed manifest. Charts and Markdown proposals from original ADR 0024 remain tentative.
- Original worker ADR 0007 requires independent execution. The implementation uses API-owned tasks and reconciles interrupted runs on startup. Preserve behavior at the boundary while moving ownership to Go workers. Do not copy startup recovery into a multi-worker deployment without execution ownership.
- The original README describes a maintainer command before the portal. The current reference routes and tests establish portal/API operation. Original ADR 0020 includes an older load path example. The reviewed implementation uses the batch `POST /api/v1/reference/loads` route. The original core ADR describes `/api/ready` and request-ID/error conventions. `api/src/app.py` currently implements `/api/health` and has no readiness route.
- Original test tooling ADR 0016 describes an adjacent test database. The reviewed API and web fixtures start disposable PostgreSQL containers. Go tests should preserve that isolation.
- The original Podman decision and existing Docker Compose database configuration coexist. Go uses Docker Compose by explicit project direction. Existing deployment topology is evidence of the previous system, and final Go production hosting is open.
- Original ADR 0017 mentions AWS S3 for elevation rasters and original ADR 0014 mentions Sentry. The Go decisions leave storage provider and production monitoring open.
- Original ADR 0022 calls for delegated database login management in Atlas. The requirement carries forward and the mechanism needs security design. Original ADR 0023's shared QGIS styles are covered by the QGIS and reference access decisions. See the [ADR coverage and follow-up proposals](adr/README.md#original-decision-coverage).
