# Project Atlas

![Status](https://img.shields.io/badge/status-early_development-orange)
![Go](https://img.shields.io/badge/Go-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-61DAFB?logo=react&logoColor=black)
![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?logo=typescript&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-4169E1?logo=postgresql&logoColor=white)
![PostGIS](https://img.shields.io/badge/PostGIS-spatial_database-4169E1)
![Docker](https://img.shields.io/badge/Docker-2496ED?logo=docker&logoColor=white)
![Traefik](https://img.shields.io/badge/Traefik-24A1C1?logo=traefikproxy&logoColor=white)
![Doppler](https://img.shields.io/badge/Doppler-secrets_management-000000)
![Architecture](https://img.shields.io/badge/architecture-modular-blue)
![License](https://img.shields.io/badge/license-not_yet_selected-lightgrey)

> **Development Status:** Project Atlas is in early development. This repository represents the Go-based implementation of the platform. The existing Python/FastAPI implementation remains independent and operational during development. Features and technologies described below represent the target system unless otherwise stated.

## Overview

**Project Atlas** is an internal geospatial project dashboard, task management, and data management platform being developed for MasTec's Geomatics group.

The platform provides a centralized workspace for managing Geomatics operations across projects throughout the United States. It combines project information, task assignments, geospatial datasets, survey information, and production workflows into a single application.

Atlas is intended to provide the Geomatics group with operational autonomy while remaining integrated with MasTec's existing enterprise systems.

**Atlas does not replace Procore.** Procore remains the company's primary platform for project management, documentation, and collaboration. Atlas manages Geomatics-specific operations and provides a controlled process for releasing completed deliverables to Procore.

The long-term goal is to reduce duplicated data entry, improve project visibility, streamline task assignment, maintain consistent spatial information, and reduce rework caused by unauthorized use of work-in-progress (WIP) data.

## Objectives

- **Centralize Geomatics operations:** Provide one location for project information, assignments, task tracking, and production status.
- **Enable task-based workflows:** Support manager-assigned tasks and a shared queue where available Geomatics Engineers (GEs) can claim work.
- **Improve project visibility:** Display nationwide project locations, current status, task progress, and available geospatial information.
- **Maintain a geospatial data platform:** Consolidate national, regional, local, and licensed GIS datasets in PostgreSQL/PostGIS.
- **Protect WIP data:** Separate internal working information from officially released deliverables.
- **Control publication:** Require appropriate review and approval before deliverables are published to Procore.
- **Reduce duplicate entry:** Integrate existing corporate project and reporting data wherever practical.
- **Standardize workflows:** Maintain Geomatics-specific standards, including point codes, terminology, and CAD conventions.
- **Preserve flexibility:** Allow application components to be developed, deployed, scaled, and replaced independently.
- **Maintain service availability:** Support application updates and rollbacks without unnecessary service interruptions.
- **Maintain infrastructure portability:** Avoid unnecessary dependencies on a particular hosting provider or orchestration platform.

## Planned Features

### Project Dashboard

A centralized view of Geomatics projects with:

- Project locations displayed on an interactive map.
- Project-specific status and production information.
- Geomatics task progress and outstanding work.
- Access to related drawings, datasets, and deliverables.
- Links to corporate project information in Procore.
- Aerial imagery, spatial datasets, and LiDAR visualization.
- Historical imagery and project progress visualization.

Project information will be synchronized from approved corporate sources where available. Atlas will maintain Geomatics-specific information that is not managed in those systems.

### Task Management

Atlas will support a task-based operational model rather than requiring a single GE to remain assigned to each project.

Two primary assignment methods are planned:

1. **Manager assignment:** A GE Manager assigns a task directly to an individual.
2. **Shared task queue:** Eligible tasks enter an unassigned queue where available GEs can claim them.

Tasks will be associated with projects and may include priorities, deadlines, descriptions, dependencies, assigned personnel, review requirements, and status history.

Team members will post written progress updates on their tasks, including blockers that require assistance.

Claiming a task must be handled atomically to prevent multiple employees from claiming the same work simultaneously.

Employee dashboards will provide visibility into assignments and available work, while managers will have visibility into workload, task progress, and outstanding deliverables.

### Geospatial Data Management

Atlas will use PostgreSQL with PostGIS as its primary spatial database.

The planned data platform will support:

- National, state, regional, and local GIS datasets.
- Licensed third-party sources, potentially including Regrid.
- Project locations, boundaries, and spatial reference information.
- Dataset metadata, provenance, and update history.
- GIS ingestion, transformation, validation, and normalization.
- Spatial queries and project-based geographic filtering.
- Standardized GIS layers for departmental use.
- Efficient delivery of spatial data for browser-based visualization.

**QGIS** will be the primary desktop environment for spatial data editing and analysis.

Atlas will provide browser-based spatial visualization and access to published geospatial information. Full desktop GIS editing functionality is not a requirement for the web application.

Large LiDAR datasets, imagery, and other geospatial files will be maintained in appropriate file or object storage rather than stored directly as database records.

### Survey Data and Standards

Atlas is intended to support department-wide consistency in survey and CAD workflows.

Planned capabilities include:

- Survey point information and metadata.
- Point code standards and descriptions.
- CAD naming and drawing conventions.
- Coordinate system profiles.
- References to relevant survey datasets and drawings.
- Departmental standards and documentation.

The scope of these capabilities will evolve as the team's requirements are defined.

### Deliverable Review and Publication

Atlas will provide a controlled release process that separates internal WIP information from completed deliverables.

The proposed lifecycle is:

**WIP → Internal Review → Approved → Published → Superseded/Archived**

A rejected revision is retained with its review notes, and the corrected work becomes a new revision.

Approved deliverables may be published to designated Procore locations through an authorized integration.

Publication records should capture the deliverable, revision, approval information, publication timestamp, destination, and result.

Atlas must not expose working files to unauthorized users merely because those files are referenced in the application. Access restrictions must also be enforced by the underlying storage systems.

The objective is to establish a traceable publication process and reduce rework caused by the use of incomplete or superseded information.

## Technology Stack

### Backend

| Component             | Technology                  | Purpose                                               |
| --------------------- | --------------------------- | ----------------------------------------------------- |
| Language              | Go                          | Application and background processing                 |
| HTTP Router           | Chi                         | HTTP routing and middleware                           |
| Database Driver       | pgx                         | PostgreSQL connectivity and connection pooling        |
| SQL Generation        | sqlc                        | Type-safe Go code generated from SQL                  |
| Dynamic SQL           | pgx                         | Dynamic spatial schemas and reference data operations |
| Migrations            | Goose                       | Version-controlled SQL database migrations            |
| API Specification     | OpenAPI                     | Documented API contracts                              |
| API Code Generation   | oapi-codegen                | Go types and HTTP interfaces                          |
| Logging               | log/slog                    | Structured application logging                        |
| Testing               | Go testing / Testcontainers | Unit and integration testing                          |
| Code Quality          | golangci-lint               | Static analysis and linting                           |
| Formatting            | gofmt / goimports           | Consistent Go formatting                              |
| Dependency Management | Go Modules                  | Dependency and toolchain version management           |

### Frontend

| Component           | Technology                    | Purpose                                          |
| ------------------- | ----------------------------- | ------------------------------------------------ |
| Framework           | React / TypeScript            | Dashboards, task management, and visualization   |
| UI Components       | Mantine / Tabler Icons        | Forms, dialogs, layout, and navigation           |
| Styling             | CSS Modules                   | Component styles in plain, modern CSS            |
| Routing             | TanStack Router               | File-based, type-safe routes                     |
| Tables              | TanStack Table                | Data tables                                      |
| Server State        | TanStack Query                | API data fetching and caching                    |
| Client State        | Zustand                       | Shared browser-only state                        |
| API Client          | Orval                         | Generated TypeScript API clients and query hooks |
| Forms               | TanStack Form / Zod           | Form state and validation                        |
| Web Maps            | MapLibre GL JS / react-map-gl | Interactive spatial visualization                |
| Basemaps            | USGS National Map             | Topographic and imagery basemaps                 |
| Point Clouds        | Potree                        | Browser-based point cloud visualization          |
| Testing             | Vitest / Testing Library      | Component and unit tests                         |
| Development Tooling | Bun / Vite+                   | Dependency management and frontend tooling       |

### Geospatial and Data Processing

| Component              | Technology                   | Purpose                                               |
| ---------------------- | ---------------------------- | ----------------------------------------------------- |
| Database               | PostgreSQL / PostGIS         | Operational and spatial data                          |
| Vector Processing      | GDAL/OGR                     | Spatial data ingestion and transformation             |
| Raster Processing      | GDAL                         | Raster and imagery processing                         |
| Point Cloud Processing | PDAL                         | LiDAR and point cloud processing                      |
| GIS Editing            | QGIS                         | Spatial data editing and analysis                     |
| File Storage           | S3-compatible object storage | Imagery, point clouds, and large datasets             |
| Background Processing  | Go                           | Reference ingestion, scheduled jobs, and integrations |
| Specialized Processing | Python, where required       | Scientific and specialized geospatial workflows       |

### Infrastructure and Operations

| Component           | Technology                | Purpose                                            |
| ------------------- | ------------------------- | -------------------------------------------------- |
| Version Control     | Git / GitHub              | Source control and collaboration                   |
| Task Automation     | Just                      | Development and operational commands               |
| Secrets Management  | Doppler                   | Secrets and environment configuration              |
| Containers          | Docker                    | Containerized application environments             |
| Orchestration       | Docker Compose            | Initial application deployment                     |
| Application Ingress | Traefik                   | Application routing and release traffic management |
| External Gateway    | Pangolin / Newt           | Secure access to demonstration infrastructure      |
| Container Registry  | GitHub Container Registry | Versioned container images                         |
| CI/CD               | GitHub Actions            | Automated testing, builds, and deployments         |
| Deployment Strategy | Blue/green                | Controlled releases and application rollback       |
| Local Kubernetes    | kind                      | Future Kubernetes development and testing          |
| Kubernetes          | K3s                       | Potential future orchestration platform            |
| Authentication      | Clerk (temporary) → Okta  | Application identity and SSO                       |
| Error Tracking      | Sentry                    | Application error tracking                         |
| CAD Documents       | Autodesk Docs             | Access to relevant drawings and documents          |

The technology stack represents the proposed implementation. Library selections, infrastructure requirements, and enterprise integration details will be documented through Architecture Decision Records (ADRs).

## Architecture

Atlas follows a modular, API-driven architecture maintained within a single repository.

The frontend, core API, background workers, and storage systems have distinct responsibilities and deployment boundaries.

```text
                       +----------------------+
                       |    React Frontend    |
                       |   Dashboard / Maps   |
                       +-----------+----------+
                                   |
                             HTTP / REST
                                   |
                       +-----------v----------+
                       |        Go API        |
                       |  Application Logic   |
                       |  Auth / Permissions  |
                       +-----------+----------+
                                   |
                       +-----------v----------+
                       |  PostgreSQL/PostGIS  |
                       |                      |
                       |    atlas database    |
                       |  reference database  |
                       +-----------+----------+
                                   |
                       +-----------v----------+
                       |  Background Workers  |
                       |   Go / GDAL / OGR    |
                       | Specialized Workers  |
                       +-----------+----------+
                                   |
                       +-----------v----------+
                       |  External Services   |
                       |  GIS / Procore /     |
                       |  Object Storage      |
                       +----------------------+
```

The diagram represents logical responsibilities and data relationships rather than a required physical deployment arrangement.

### Modular Architecture

The Go backend will follow a domain-oriented modular monolith architecture.

Application domains may include:

- Users and permissions
- Projects
- Tasks
- Datasets
- Survey data
- Standards
- Reference data
- Deliverables
- Enterprise integrations
- Auditing

Business rules should remain separate from HTTP routing and infrastructure-specific dependencies wherever practical.

The frontend communicates through a documented API rather than accessing application tables directly.

Background workers execute independently of the API process and communicate using defined job contracts and controlled database and storage access.

The API and Go workers may share internal packages within the same Go module while producing separate executables and container images.

These boundaries support independent deployment and scaling without introducing unnecessary microservice complexity.

### API Contracts

OpenAPI will define the interface between the backend and frontend.

The specification will be used to generate Go API interfaces and TypeScript clients through oapi-codegen and Orval.

API changes must consider compatibility with existing clients, particularly when multiple application versions are running during deployment.

Where practical, the existing API contracts will be preserved during the transition from FastAPI to Go.

### Background Workers

Long-running and scheduled processing will execute independently of the HTTP API.

Planned worker responsibilities include:

- GIS data acquisition and ingestion.
- Reference data loads and scheduled source update checks.
- Archive downloads, extraction, and caching.
- Coordinate transformations and geometry validation.
- Raster, imagery, and point cloud processing.
- Procore project synchronization.
- Approved deliverable publication.
- Other enterprise integrations.

Go will be the primary language for background processing and orchestration.

Specialized Python workers may be introduced where Python's geospatial or scientific libraries provide a practical advantage.

Background processing must support:

- Persistent job state and ownership.
- Controlled concurrency.
- Progress reporting.
- Cancellation and timeouts.
- Retry and failure handling.
- Graceful shutdown.
- Recovery from interrupted processing.

The durable job queue and scheduling implementation remain under evaluation.

### Database

Atlas uses two logical databases within a PostgreSQL instance:

| Database    | Responsibility                                                                |
| ----------- | ----------------------------------------------------------------------------- |
| `atlas`     | Projects, tasks, deliverables, project GIS data, standards, and audit records |
| `reference` | Public and licensed GIS reference datasets                                    |

The databases maintain separate schemas, migration histories, connection pools, and access permissions.

#### Atlas Database

| Schema       | Responsibility                                                 |
| ------------ | -------------------------------------------------------------- |
| `operations` | Users, roles, projects, tasks, deliverables, and publications  |
| `gis`        | Project-specific spatial data, datasets, and survey points     |
| `standards`  | Coordinate system profiles and point codes                     |
| `audit`      | Records of inserts, updates, and deletes on application tables |

Roles and permissions are managed within Atlas. The identity provider handles authentication, while Atlas controls application authorization.

Database-level auditing must capture changes made through both the application and authorized external tools, including QGIS.

#### Reference Database

The `reference` database provides GIS layers for the Risk Management and Estimating team, initially focusing on Texas.

Reference datasets include:

- Wetlands and streams.
- Floodplain boundaries.
- Cultural and historical sites.
- Critical habitats.
- Oil and gas wells and pipelines.
- Electric transmission lines.
- Water wells.
- Protected lands.
- Parcels.
- Soils.

The reference database follows these principles:

- QGIS users connect directly over TLS using read-only credentials.
- Authorized maintainers manage dataset ingestion and refresh operations.
- Source definitions and dataset metadata are maintained within the database.
- State-based datasets use a `state` column rather than separate tables for every state.
- Elevation rasters and other large raster datasets are maintained in object storage.
- Dataset publication must be transactional to prevent incomplete data from becoming available to users.

### Reference Data Ingestion

The Go implementation will preserve the established data-driven ingestion model from the original Atlas implementation.

Reference data ingestion will use GDAL/OGR for spatial transformations and PostgreSQL/PostGIS for staging, normalization, and publication.

```text
Source Definition
       |
       v
Download / Remote Service
       |
       v
Archive Extraction / Cache
       |
       v
GDAL / OGR Processing
       |
       v
PostGIS Staging Tables
       |
       v
Validation / Normalization
       |
       v
Transactional Publication
       |
       v
Published Reference Layers
```

The ingestion engine will support:

- Configurable source definitions.
- Federal and state-specific sources.
- File downloads and remote GIS services.
- Shared download caching.
- Source availability and update checks.
- Coordinate transformation to the established reference CRS.
- Dynamic provider attribute handling.
- State-specific spatial filtering.
- Transactional replacement of published datasets.
- Load history and progress tracking.
- Controlled concurrency and cancellation.
- Temporary file and staging table cleanup.

The existing ingestion implementation and its tests will serve as functional references during development.

Performance improvements will be evaluated through representative dataset benchmarks rather than assuming that a change in programming language alone will improve ingestion throughput.

## Containers and Deployment

Atlas will use Docker for containerized application deployment.

Docker Compose will provide the initial deployment environment, with Kubernetes remaining a future option when infrastructure requirements justify its adoption.

### Application Services

| Service             | Responsibility                                        |
| ------------------- | ----------------------------------------------------- |
| `atlas-web`         | React frontend and static assets                      |
| `atlas-api`         | Go HTTP API                                           |
| `atlas-reference`   | Reference data ingestion and scheduled processing     |
| `atlas-migrations`  | On-demand database migration execution                |
| `traefik`           | Application ingress and release routing               |
| Specialized workers | Additional processing services introduced as required |

Application services will produce independently deployable container images.

PostgreSQL/PostGIS and persistent object storage will remain independent of the application release lifecycle.

### Application Routing

The browser communicates with Atlas through a single origin.

Traefik routes:

- `/api/*` to the Go API.
- All other application paths to the frontend.

During native frontend development, the Vite development server forwards API requests to the Go backend.

This architecture avoids unnecessary cross-origin communication between the frontend and backend.

### External Access

Pangolin and Newt will provide secure external connectivity to authorized development and demonstration environments.

```text
                    +----------------------+
                    |        Users         |
                    +-----------+----------+
                                |
                              HTTPS
                                |
                    +-----------v----------+
                    |       Pangolin       |
                    | TLS / Access Control |
                    +-----------+----------+
                                |
                         Encrypted Tunnel
                                |
       +------------------------v------------------------+
       |               Application Server               |
       |                                                 |
       |                      Newt                       |
       |                       |                         |
       |                    Traefik                      |
       |                       |                         |
       |           +-----------+-----------+             |
       |           |                       |             |
       |       Atlas Web               Atlas API         |
       |                                   |             |
       |                           Background Workers    |
       +-----------------------------------+-------------+
                                           |
                                  PostgreSQL / PostGIS
```

Pangolin is an infrastructure-level access gateway, not a replacement for Atlas authentication and authorization.

Atlas must remain deployable behind other approved ingress and access-control systems without application code changes.

### Blue/Green Deployment

Atlas will use a blue/green deployment strategy to minimize application downtime during releases.

Two application environments will temporarily operate alongside one another:

- **Blue:** The currently active release.
- **Green:** The candidate release.

```text
                         Traefik
                            |
                 +----------+----------+
                 |                     |
          Blue Environment      Green Environment
          +---------------+     +---------------+
          | Atlas Web     |     | Atlas Web     |
          | Atlas API     |     | Atlas API     |
          +-------+-------+     +-------+-------+
                  |                     |
                  +----------+----------+
                             |
                  PostgreSQL / PostGIS
```

The deployment process will:

1. Build and test immutable container images.
2. Publish versioned images to the container registry.
3. Apply backward-compatible database migrations where required.
4. Start the inactive application environment.
5. Validate application readiness and critical functionality.
6. Switch production traffic to the new release.
7. Monitor the release while retaining the previous environment for rollback.
8. Drain and remove the previous environment after validation.

Database changes must support both application versions during the transition.

Destructive schema changes must be separated from releases that introduce replacement structures or functionality.

Frontend assets required by existing browser sessions must remain available during release transitions.

Background workers will have an independent deployment lifecycle to prevent routine dashboard and API releases from interrupting long-running ingestion jobs.

Blue/green deployment reduces application release downtime but does not provide protection against every infrastructure failure.

### Hosting Environments

| Environment                  | Infrastructure                                           |
| ---------------------------- | -------------------------------------------------------- |
| Local Development            | Native development tools, Docker Compose, local PostGIS  |
| Development/Demo             | DigitalOcean Droplets, Docker Compose, Traefik, Pangolin |
| Production                   | To be determined                                         |
| Future Kubernetes Testing    | kind                                                     |
| Future Kubernetes Deployment | K3s or an approved managed Kubernetes platform           |

DigitalOcean provides the current development and demonstration infrastructure.

Final production hosting, infrastructure ownership, network architecture, security requirements, persistent storage, and orchestration will be determined with the appropriate MasTec stakeholders.

Production deployment must not depend on personal infrastructure or accounts without corporate authorization.

## Enterprise Integrations

Atlas will integrate with existing MasTec systems rather than duplicate their responsibilities.

### Procore

**Status: Discovery / Planned**

Procore remains the authoritative corporate project-management and collaboration platform.

Potential integration capabilities include:

- Synchronizing project identifiers and relevant metadata.
- Linking Atlas records to their corresponding Procore projects.
- Retrieving approved document information.
- Publishing approved Geomatics deliverables.
- Recording publication identifiers and revision information.
- Responding to supported project and document changes.

The integration will use officially supported Procore APIs where permissions and available functionality allow.

The specific Procore tools, API access, available project fields, and publication workflows remain under investigation.

### Power BI

**Status: Discovery / Planned**

MasTec already uses Power BI for departmental and management reporting.

Atlas may integrate with the existing reporting environment to reduce duplicate data entry and reuse available corporate information.

Potential approaches include:

- Reading approved data from an existing corporate reporting source.
- Providing Atlas operational metrics to Power BI.
- Displaying authorized Power BI reports within Atlas.
- Using shared project identifiers to correlate Geomatics activity with corporate reporting.

The underlying data sources, semantic models, access permissions, and available APIs have not yet been confirmed.

Atlas will not treat Power BI reports as an authoritative transactional data source without identifying their underlying systems.

### Autodesk Docs

**Status: Planned**

Atlas will provide access to relevant design and CAD documents through Autodesk Docs.

Integration details, authentication, and permitted document operations remain to be established.

### GIS Data Providers

**Status: Planned for Go Implementation**

Sources include:

- USGS
- USFWS, FEMA, NPS, and USDA NRCS
- NOAA / NGS
- U.S. Census Bureau
- Texas state agencies, including TxGIO, TCEQ, TWDB, Railroad Commission, and Texas Historical Commission
- OpenStreetMap
- County and municipal GIS systems
- Regrid and other licensed providers

Supported acquisition methods may include REST APIs, GIS services, downloads, managed file transfer services, and bulk dataset delivery.

All external datasets must be handled according to their licensing, accuracy, attribution, and redistribution requirements.

## Data Ownership and Access Control

Atlas is intended to maintain clear boundaries between corporate project information, Geomatics operations, and external GIS data.

Guiding principles:

1. Corporate project information remains authoritative in its designated enterprise system.
2. Atlas owns Geomatics-specific tasks, assignments, production workflows, and internal release records.
3. Spatial reference datasets retain source and provenance information.
4. External data must not be duplicated or independently edited without a documented reason.
5. WIP information remains restricted to authorized personnel.
6. Only approved deliverables may be released through the official publication process.
7. Database and storage permissions enforce access restrictions independently of the user interface.
8. Application data changes are recorded in the audit log, including authorized edits made directly in QGIS.
9. Authentication and application authorization remain separate responsibilities.
10. Development, demonstration, and production environments maintain appropriate data and credential isolation.

Specific role definitions and permission policies are still being developed.

## Repository Structure

Atlas is maintained as a monorepo containing independently developed and deployable application components.

The initial repository structure is:

```text
project-atlas-go/
├── .github/
├── api/
├── deploy/
├── docs/
│   └── adr/
├── web/
├── .gitignore
├── justfile
└── README.md
```

The anticipated structure as implementation progresses is:

```text
project-atlas-go/
├── .github/
│   └── workflows/
├── api/
│   ├── cmd/
│   │   ├── atlas/
│   │   │   └── main.go
│   │   └── worker/
│   │       └── main.go
│   ├── internal/
│   │   ├── config/
│   │   ├── database/
│   │   ├── server/
│   │   ├── auth/
│   │   ├── projects/
│   │   ├── tasks/
│   │   ├── reference/
│   │   ├── datasets/
│   │   ├── standards/
│   │   └── deliverables/
│   ├── migrations/
│   │   ├── atlas/
│   │   └── reference/
│   ├── go.mod
│   ├── go.sum
│   ├── sqlc.yaml
│   ├── .golangci.yml
│   ├── Dockerfile
│   └── Dockerfile.worker
├── web/
│   ├── public/
│   ├── src/
│   ├── package.json
│   ├── bun.lock
│   └── Dockerfile
├── contracts/
│   └── openapi.yaml
├── deploy/
│   ├── local/
│   ├── traefik/
│   ├── scripts/
│   └── kind/
├── docs/
│   ├── adr/
│   ├── atlas-db.dbml
│   └── reference-db.dbml
├── .editorconfig
├── .gitignore
├── compose.yaml
├── doppler.yaml
├── justfile
└── README.md
```

The repository structure will evolve as features are introduced. Directories and configuration files will be added when required rather than scaffolded prematurely.

Specialized Python workers may be introduced as an additional top-level application component when required.

## Development

### Requirements

The anticipated development environment includes:

- Git
- GitHub CLI
- Go
- Node.js
- Bun
- Just
- Doppler CLI
- Docker Engine or Docker Desktop
- Docker Compose
- GDAL/OGR for reference data processing
- PostgreSQL/PostGIS for database-dependent features

Additional development tools will be introduced as implementation progresses.

### Dependency Management

Each application component manages its own dependencies using its native tooling.

| Component                   | Dependency Management |
| --------------------------- | --------------------- |
| Go API and workers          | Go Modules            |
| React frontend              | Bun                   |
| Python workers, if required | uv                    |
| Development commands        | Just                  |

Runtime and dependency versions will be defined through application manifests, lockfiles, container build definitions, and CI configuration.

### Development Workspace

Although Atlas is maintained within a single Git repository, application directories are independent development projects.

| Directory             | Development Environment                             |
| --------------------- | --------------------------------------------------- |
| `api/`                | GoLand or another Go-compatible IDE                 |
| `web/`                | WebStorm or another TypeScript-compatible IDE       |
| Future Python workers | PyCharm or another Python-compatible IDE            |
| Repository root       | Terminal, NeoVim, or another general-purpose editor |

Language-specific formatting, inspections, and development tooling should remain scoped to their respective application directories.

Git operations, infrastructure management, documentation, and repository-wide commands are performed from the repository root.

### Configuration and Secrets

Doppler will manage environment-specific application configuration and secrets.

Sensitive values must not be committed to the repository, embedded in container images, or exposed through frontend builds.

Development, demonstration, and production environments will maintain independent configurations and credentials.

### Local Infrastructure

Docker Compose will provide local infrastructure, including PostgreSQL with PostGIS.

The local PostgreSQL instance will contain separate `atlas` and `reference` databases with appropriate roles and permissions.

Database schemas will be managed through version-controlled SQL migrations.

Application development may run natively against containerized infrastructure or entirely within containers, depending on the development workflow.

### Task Automation

Repository-wide development and operational commands will be managed through the root `justfile`.

Planned recipes will cover:

- Infrastructure startup and shutdown.
- API and frontend development servers.
- Background worker execution.
- Database migrations.
- API contract and client generation.
- Formatting and linting.
- Unit and integration testing.
- Container builds.
- Deployment operations.

Setup and startup instructions will be added as the application foundation and corresponding recipes are implemented.

## Testing and Code Quality

Testing is an integral part of application development.

The existing Atlas implementation and its tests will provide behavioral references for the Go implementation.

The testing strategy will include:

- Go unit tests for application and domain logic.
- HTTP integration tests for API behavior.
- PostgreSQL/PostGIS integration tests using Testcontainers.
- Reference ingestion tests using representative spatial datasets.
- Transactional publication and concurrency tests.
- Cancellation, timeout, and interrupted-job recovery tests.
- Frontend unit and component tests.
- API contract compatibility checks.
- Deployment readiness and rollback validation.

Code formatting, linting, and automated tests must be consistent between local development and CI environments.

## Continuous Integration and Deployment

GitHub Actions will provide automated testing, validation, container builds, and deployment workflows.

The monorepo will support component-specific pipelines so that unrelated application components do not require unnecessary rebuilds.

Container images will be published to GitHub Container Registry and identified using release versions and immutable commit references.

Deployment workflows will use prebuilt container images rather than compiling application code on deployment servers.

Production deployment will require appropriate validation, authorization, and environment-specific credentials.

## Development Roadmap

The roadmap separates the Go implementation and migration effort from the broader Atlas product roadmap.

### Implementation and Migration

| Phase | Scope                                                                        | Status      |
| ----- | ---------------------------------------------------------------------------- | ----------- |
| 1     | Repository setup and architecture decisions                                  | In progress |
| 2     | Docker, Doppler, Just, and local PostGIS infrastructure                      | Planned     |
| 3     | Go application foundation, configuration, logging, and database connectivity | Planned     |
| 4     | Database schemas, SQL migrations, and API contracts                          | Planned     |
| 5     | Reference database API and source management                                 | Planned     |
| 6     | Reference ingestion engine and independent background processing             | Planned     |
| 7     | Existing React frontend integration                                          | Planned     |
| 8     | CI/CD, container registry, and demonstration deployment                      | Planned     |
| 9     | Blue/green deployment and rollback validation                                | Planned     |
| 10    | Feature parity, performance benchmarking, and transition                     | Planned     |

The original Python/FastAPI implementation will remain independent throughout development.

The transition will occur only after the Go implementation satisfies the required functional, data integrity, and operational requirements.

### Product Development

| Phase | Scope                                                   | Status    |
| ----- | ------------------------------------------------------- | --------- |
| 1     | Reference database and Texas GIS layers                 | Planned   |
| 2     | Managed reference database access and QGIS connectivity | Planned   |
| 3     | Team dashboard demonstration                            | Planned   |
| 4     | Identity, roles, and project management                 | Planned   |
| 5     | Task assignments and shared task queue                  | Planned   |
| 6     | Reference data administration                           | Planned   |
| 7     | Datasets, imagery, and point clouds                     | Planned   |
| 8     | Survey data and departmental standards                  | Planned   |
| 9     | Advanced project mapping                                | Planned   |
| 10    | Deliverable review and publication                      | Planned   |
| 11    | Procore and reporting integrations                      | Discovery |
| 12    | Production deployment and operational hardening         | Planned   |

The roadmap is directional rather than a fixed implementation schedule. Priorities may change as departmental requirements and enterprise integration capabilities become clearer.

### Future Features

Planned after MVP. Not yet scheduled.

- **Nationwide reference data:** Expand existing reference layers to additional states.
- **Licensed reference data:** Integrate approved commercial datasets, including potential Regrid parcel data.
- **Scheduling view:** Calendar and Gantt views of tasks, including critical path calculations.
- **Resource loading:** Visualize employee workload across project schedules.
- **Weekly AI summary:** Summarize task progress updates and blockers before weekly team meetings.
- **Advanced spatial delivery:** Evaluate dedicated vector and raster tile services as visualization requirements increase.
- **Kubernetes orchestration:** Introduce Kubernetes when scaling, availability, or infrastructure requirements justify the additional complexity.

## Architecture Decision Records

Architecture decisions are maintained in [`docs/adr/`](docs/adr/).

ADRs document significant technology choices, the problems they address, alternatives considered, and their consequences.

An accepted ADR records a decision at a point in time. It does not prevent future changes. Decisions may be superseded by new ADRs as requirements evolve.

Relevant decisions from the original Atlas implementation will be reviewed and incorporated where they remain applicable.

## Project Status

Project Atlas is an internal departmental initiative under active development.

This repository establishes the Go-based implementation of the platform while preserving the established product objectives, business requirements, and geospatial data architecture.

Its scope, integrations, deployment infrastructure, and implementation details will continue to evolve.

This README is a living document and will be updated as features are implemented, architectural decisions are made, and enterprise integration requirements are confirmed.

## License

A project license has not yet been selected. Until a license is established, the repository should not be assumed to grant permission for external reuse or redistribution.
