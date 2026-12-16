# Release readiness

## IAM release blockers

The [Phase 4 transition](iam-transition.md) requires verified audience issuance, controlled administrator bootstrap, a second recovery administrator and a complete reviewed mapping before switching. Legacy slots can still trust retired grants. Keep them isolated after the switch.

The [IAM roadmap](iam-roadmap.md) requires isolated evidence for administrator continuity, migration and rollback, authorization on both slots, live revocation, invitation and reset recovery, audit redaction, restricted provisioning and QGIS access. Capture actual effective privileges and session termination, including failure recovery. Existing Clerk smoke tests and publication fixtures do not qualify these controls. Owner approval remains necessary for production.

Verify [Phase 5](iam-administration.md) invitation delivery, proof binding and session revocation in the isolated tenant. Confirm database suspension through Phase 6 before relying on offboarding.

During Phase 8, review ingress rate limits and audit storage capacity under repeated unauthenticated requests. Each denied request writes permanent evidence and uses an Atlas database connection.

## Current decision

The branch is a development candidate. Functional parity and production cutover acceptance remain open.

## Verification recorded

- Python baseline `f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b`. Runtime FastAPI OpenAPI captured. 334 backend and 27 frontend tests passed against isolated fixtures.
- The Go candidate implements a Chi API, independent River worker, protected catalog and load routes, and a React frontend for the current catalog and load workflows. Go and TypeScript contracts are generated. See the [parity matrix](parity-matrix.md).
- PostGIS tests cover forward migrations, preservation of an inherited state view and sources, transactional batch submission, source precedence, cancellation, worker completion, clipping, validation rollback, dynamic attributes and a checkpointed artifact through worker publication.
- QGIS opened an isolated read-only state view and verified its feature and EPSG:4326 CRS. A separate PostGIS restore preserved the fixture state view, its geometry, the read-only grant and all 112 sourced IDs. The timed restore and verification took 0.45 seconds for the small local dump. Production TLS, styles, grants and restore duration remain unverified.
- The isolated seed import inserted 112 source definitions and a repeat run recognized all 112. Bounded live checks received a strong validator from the USGS archive endpoint and a GML feature from the USDA WFS. The USDA hits response omitted its count. Full provider ingestion remains unverified. [Source inventory](source-inventory.md)
- The API, migration, worker and web images built and the local Compose stack started. Traefik served the frontend and API under one origin. A Chromium smoke test verified that the protected route refused access when the browser's Clerk setup was absent.
- A deliberate local database interruption returned HTTP 503. The request log and corresponding error trace were located through Grafana in Loki and Tempo, and the 503 metric was available in Prometheus. A separate authenticated load through Traefik produced an isolated DNS failure. Grafana showed the worker log, matching extract span and failed-stage metric.

- Isolated [history](legacy-history.md), [publication grants and QGIS](grants-rehearsal.md), [loader recovery](reference-load-behavior.md) and [provider family](source-inventory.md) rehearsals cover the Python reference workflows. These fixtures do not qualify live national releases or production role assignments.

### Worker and shared resource recovery

- **#21** — In `TestTransactionalSubmissionAndCancellation`, a child process exited abruptly after writing a running stage and a staged feature in isolated PostGIS. The test aged only the dead job's attempt timestamp to reach River's rescue threshold. A fresh worker recovered the same job on attempt two, cleared abandoned rows, rejected the old owner's publication and committed one fixture publication. The existing deadline, cancellation, failed status write and lost acknowledgement tests cover the other failure paths described in [load recovery](reference-load-behavior.md). The test uses a staging fixture and the same worker build on both attempts.
- **#10** — In `TestWorkerReusesVerifiedArtifactAndPublishes`, one waiter timed out independently while the owner held the lease. The owner's partial write failed with unexpected EOF. The test supplied a cooldown on permit release and verified that two layers shared one successful replacement transfer after the cooldown.

## Final reference cycle

- Issues #5–8 and #24 have local coverage for authorized draft inspection, provider sampling, offline layer and field discovery, stale results, state and mode guidance, interrupted streams and conditional refresh. Rehearse the signed-in workflow with approved providers before cutover.
- The [large-load qualification](large-loads.md) covers archive capacity and deadlines (#16). The [Wetlands replay](wetlands-replay.md) identifies the Arkansas staging limit and Alabama precision loss (#17). Full publication of both releases remains a release check.
- The [seven-fixture comparison](provider-compatibility.md) records the Python and Go differences for #18. The owner accepted current Go behavior for this cycle. Verify compatibility with restored target columns and downstream consumers before cutover.

## Outstanding release criteria

- Rehearse the [Go worker downgrade](cutover-runbook.md#go-worker-downgrade-and-recovery) with the actual candidate and rollback images on an isolated restore. Include a missing checkpoint file, changed validator and an interrupted publication. Verify compatible recovery before starting the older image, then compare committed slices and provenance. Cross-version recovery has not been rehearsed.

- Live provider inspection, advanced provider and dataset administration, service-specific health and version monitoring, configurable freshness policy and authorized automatic refresh. Manual and opt-in scheduled direct-HTTP checks, NDJSON progress and strong-ETag artifact reuse are implemented.
- Representative end-to-end provider verification for USDA completeness, GoAnywhere county shares, large ArcGIS workloads and the USGS archive. The USGS release exceeds the default development artifact byte limit. Download checkpoints cover run retries. Direct HTTP can also reuse bytes across runs after a strong validator check. Shared transfer leases and retention have isolated test coverage. Byte-range resumption and a deployed worker restart rehearsal remain open.
- Complete stage progress and cancellation recovery, operator links to correlated diagnostics, and dashboard coverage across worker queues, provider health, publication, artifacts, dataset freshness and database performance. The current dashboards cover API health and ETL stages.
- Production-grade database privilege grants, Clerk and Doppler provisioning, deploy-time topology, notification destinations, telemetry budgets, and enterprise network access.
- Verification against a restored, authorized copy of the production database, including QGIS styles, user grants, downstream views, historical runs and source checks. No QGIS end-to-end production rehearsal or representative performance comparison has been run.
- Complete compatibility verification of relied-upon error bodies and all APIs. The initial Go authorization model adds Clerk and Atlas role requirements. Development source URL validation limits outbound inputs to HTTPS and approved hosts.

## Future multi-user operations

- Track durable import receipts so a maintainer can verify the outcome of an interrupted confirmation even after later edits. Until then, follow the [catalog reconciliation procedure](reference-load-behavior.md#manage-source-definitions-in-the-browser) before retrying.
- Keep the current catalog transaction lock and reference connection pool. Revisit them if measured lock waits or pool saturation during imports delay catalog reads, checks or load submissions.

## Cutover prerequisites

Require closed parity gaps, verified role mapping and production access, measured capacity, a verified backup/restore, provider licensing and egress authorization, QGIS and downstream consumer acceptance, and owner approval before staging a production migration or switching traffic. See the [migration, cutover and rollback procedures](cutover-runbook.md).
