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
2. Freeze Python source edits, including the separate administration interface and direct writes. Quiesce Python publication and scheduling. Reject new submission, drain or explicitly cancel running work, verify its queue is empty, and record the last successful publication per scope.
3. After all writes stop, capture a fresh recovery backup and role inventory. Record the recovery point and checksum, verify a restore in isolation, and keep this backup separate from rehearsal data. Stop if verification fails.
4. Export the frozen Python catalog again in a read-only transaction. Apply approved migrations and import this export only after rehearsal succeeds. Compare every source by ID, coverage, provider, retrieval settings, filters, enabled and heavy flags, licensing and attribution against the active Go revisions. Check publication views and grants. Resolve discrepancies before switching, including existing IDs skipped by the importer. Retain the verified export for rollback.
5. Verify candidate API readiness, Clerk roles, the isolated worker queue, stage telemetry and capacity. Bring up the Go workers after the Python publisher is confirmed quiescent.
6. Switch the frontend and API together through Traefik. Keep Python read-only and enable Go edits only after catalog verification. Smoke-test sign-in, layer browse, an approved load, stage monitoring, and QGIS read connectivity. Record telemetry and run IDs.
7. Keep the prior Python images and configuration available during the rollback window. Review load outcomes, provider failures and reference grants before closing the window.

## Rollback

1. Freeze Go and Python source edits. Pause submission and scheduling. Quiesce Go workers and verify that no publication transaction is active. Preserve artifact, queue, execution and telemetry evidence.
2. Compare active Go source revisions and audit history against the frozen export. Reconcile additions, edits, retirements and disabled sources in Python through an approved procedure. Verify equivalent settings by ID and record the result. Keep both publishers and editors paused if any change cannot be represented safely.
3. Switch both Traefik routes back to the recorded Python backend and frontend. Run Python health and QGIS read checks before re-enabling its publisher.
4. Keep committed additive migrations. Reconcile completed Go publications using their execution and publication records, and confirm each is readable by Python and QGIS. For incompatible data changes, recover the affected state slices from the verified backup under a separately approved recovery procedure.
5. Resume Python publication, scheduling and edits only after the catalog and data checks pass. Record the restored version, state-slice exceptions and operator actions. Leave the Go candidate isolated for diagnosis and rehearse the next cutover against a fresh restore.
