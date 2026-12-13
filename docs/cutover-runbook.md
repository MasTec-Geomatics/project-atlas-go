# Project Atlas migration and cutover

Production adoption requires owner approval and an approved maintenance window. The [release readiness record](release-readiness.md) lists the gaps in the current candidate. Local commands and fixture evidence are documented separately. [Local environment](../deploy/local/README.md)

## Inventory and rehearse

1. Use an authorized read-only PostgreSQL session to inventory database and extension versions, Alembic head, schemas and owners, layers and geometry types, state views and dependencies, spatial indexes, readers and maintainers, default privileges and layer styles. Record source IDs, source checks, load history and any legacy rows without source signatures. Preserve the inventory securely.
2. Identify downstream QGIS projects and direct SQL consumers. Capture representative read queries, TLS settings, expected view columns and geometries, style selections and connection role requirements. Confirm licensing and retention for source downloads and backups.
3. Make an approved reference backup with roles captured separately. Record the snapshot time and checksum. Restore to an isolated environment, check PostGIS extension compatibility and verify layer counts by state, spatial indexes, view definitions, styles and grants. Record measured restore duration and data recovery point.
4. Build the API, web, worker and migration images from the verified release commit. Supply runtime secrets through approved Doppler projects. Pin the candidate to immutable image digests and configure the exact Clerk issuer, public verification key and authorized web origin. Record the operator, endpoints and deployment evidence.
5. Apply forward migrations to the restored candidate. Review new schemas, migration history, job tables and privileges. Confirm the Python application's read paths and QGIS connections remain compatible with the additive schema.
6. Export legacy sources through a read-only transaction and validate before importing. Match legacy IDs and attributes after import. Retain original history and provenance in place during adoption. Verify any history translation separately if the candidate intends to present legacy runs in its API.
7. Load a representative state from a deterministic or approved representative provider. Verify successful insert, clipping, preservation of unrelated state slices, QGIS layer visibility and failure rollback. Rehearse cancellation, interrupted-job recovery, and restoration of the previous published layer after an operational issue.

## Cutover

1. Record the active Traefik frontend/API targets and a rollback route configuration. Stage the candidate on an approved preview hostname without publishing to live slices.
2. Quiesce Python publication and scheduling. Reject new submission, drain or explicitly cancel running work, verify its queue is empty, and record the last successful publication per scope.
3. Apply approved migrations and import only after the candidate rehearsal has passed. Confirm expected source counts, applications' compatibility, and unchanged published views and grants.
4. Verify candidate API readiness, Clerk roles, the isolated worker queue, stage telemetry and capacity. Bring up the Go workers after the Python publisher is confirmed quiescent.
5. Switch the frontend and API together through Traefik. Smoke-test sign-in, layer browse, an approved load, stage monitoring, and QGIS read connectivity. Record telemetry and run IDs.
6. Keep the prior Python images and configuration available during the rollback window. Review load outcomes, provider failures and reference grants before closing the window.

## Rollback

1. Pause submission and scheduling. Quiesce Go workers and verify that no publication transaction is active. Preserve artifact, queue, execution and telemetry evidence.
2. Switch both Traefik routes back to the recorded Python backend and frontend. Run Python health and QGIS read checks before re-enabling its publisher.
3. Keep committed additive migrations. Reconcile completed Go publications using their execution and publication records, and confirm each is readable by Python and QGIS. For incompatible data changes, recover the affected state slices from the verified backup under a separately approved recovery procedure.
4. Resume Python publication after the data checks. Record the restored version, state-slice exceptions and operator actions. Leave the Go candidate isolated for diagnosis and rehearse the next cutover against a fresh restore.
