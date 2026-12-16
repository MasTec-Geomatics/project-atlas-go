# Project Atlas migration and cutover

Production adoption requires owner approval and an approved maintenance window. The [release readiness record](release-readiness.md) lists the gaps in the current candidate. Local commands and fixture evidence are documented separately. [Local environment](../deploy/local/README.md)

Before cutover, rehearse the maintainer’s unsaved-link inspection workflow (SRC-02) with approved providers. The installed-source checks route does not inspect candidate links.

For a candidate containing centralized IAM, apply the [identity migration and rollback gates](iam-roadmap.md#migration-and-rollback) before routing traffic. Never restore an older authorization path that would reinstate revoked access.

## Inventory and rehearse

1. Use an authorized read-only PostgreSQL session to inventory database and extension versions, Alembic head, schemas and owners, layers and geometry types, state views and dependencies, spatial indexes, readers and maintainers, default privileges and layer styles. Record source IDs, source checks, load history and any legacy rows without source signatures. Preserve the inventory securely.
2. Identify downstream QGIS projects and direct SQL consumers. Capture representative read queries, TLS settings, expected view columns and geometries, style selections and connection role requirements. Confirm licensing and retention for source downloads and backups.
3. Make an approved reference backup with roles captured separately. Record the snapshot time and checksum. Restore to an isolated environment, check PostGIS extension compatibility and verify layer counts by state, spatial indexes, view definitions, styles and grants. Record measured restore duration and data recovery point.
4. Build the API, web, worker and migration images from the verified release commit. Supply runtime secrets through approved Doppler projects. Pin the candidate to immutable image digests and configure the exact Clerk issuer, public verification key and authorized web origin. Record the operator, endpoints and deployment evidence.
5. Apply forward migrations to the restored candidate. Review new schemas, migration history, job tables and privileges. Confirm the Python application's read paths and QGIS connections remain compatible with the additive schema.
6. Export legacy sources through a read-only transaction and validate before importing. Match legacy IDs and attributes after import. Retain original history and provenance in place during adoption. Verify any history translation separately if the candidate intends to present legacy runs in its API.
7. Load a representative state from a deterministic or approved representative provider. Verify successful insert, clipping, preservation of unrelated state slices, QGIS layer visibility and failure rollback. Rehearse cancellation, interrupted-job recovery, and restoration of the previous published layer after an operational issue. Use only the isolated restore to rehearse recovering an incompatible slice, then repeat the Python and QGIS reads before allowing traffic.

### Source ID prerequisite

The supported starting point is the Python database with no Go catalog. Apply the complete Goose history before importing any sources. Never stop at version 9 to seed the catalog. For an existing development snapshot through version 9, check the following on an isolated restore before applying version 10.

```sql
SELECT COALESCE(legacy_source_id, id) AS proposed_id, count(*)
FROM atlas_etl.sources
GROUP BY 1
HAVING count(*) > 1 OR COALESCE(legacy_source_id, id) NOT BETWEEN 1 AND 1099511627775;
```

Any result blocks that upgrade. Version 10 preserves legacy IDs and reserves the upper range for generated IDs. Keep the snapshot intact. Rehearse on a fresh restore of the Python baseline, run all migrations first, import the frozen catalog and reconcile any Go-only changes separately. Stop for owner review if history or references cannot be preserved. Never renumber source rows, edit applied migrations or mark a failed migration as successful.

### Approve inherited publication targets

Apply all reference migrations through 00016 before starting the new workers. Drain older workers first and keep them offline during the handoff. Reference migration 00014 starts with an empty approval list. Run the migration before deploying the new worker. Stop older publishers first. A catalog entry alone cannot authorize changes to existing data. A new table or state view created by the worker is recorded in the same transaction as publication. For any existing relation, including prior Go outputs, an authorized database owner must first check its ownership, definition, grants, dependencies, current contents and rollback evidence against the approved inventory.

During isolated rehearsal, verify each dataset and state view separately. For example, after approval of the table `hydro.streams` and its TX view, the owner can record those exact objects in the reference database with the following statement. Require two returned rows for this example. Run it in an explicit transaction. Check each returned identity against the inventory before committing. Roll back on any discrepancy.

```sql
INSERT INTO atlas_etl.publication_relations (dataset_id, relation_name, relation_oid)
SELECT d.id, c.relname, c.oid
FROM atlas_etl.datasets d
JOIN pg_namespace n ON n.nspname = d.publication_schema
JOIN pg_class c ON c.relnamespace = n.oid
WHERE d.publication_schema = 'hydro' AND d.publication_table = 'streams'
  AND ((c.relname = 'streams' AND c.relkind = 'r')
    OR (c.relname = 'streams_tx' AND c.relkind = 'v'))
RETURNING dataset_id, relation_name, relation_oid;
```

Worker-created state views follow new attributes automatically. Grant access to these views only to readers authorized for the entire layer. Manual adoption keeps the existing state view definition intact by default, including any column restrictions. After a separate access review, the database owner may set `allow_view_expansion` on a specific approved state view only when all readers may see every current and future column and the standard state filter is appropriate. This permits the worker to replace its definition on publication. Leave the flag disabled for restricted projections.

Repeat the approval check after the frozen import, before enabling workers. Never copy object identifiers between databases. After a logical restore or object replacement, keep workers stopped until the owner has reconciled stale entries against the newly approved identities. If an approved object is missing, publication stops before creation. Restore the missing object and revalidate its identity, or have the owner retire the stale approval in a reviewed transaction before authorizing a fresh publication. Never automatically transfer approval by name. Grant no approval-table writes to API or catalog accounts. The worker needs only SELECT and INSERT on this table. Limit its schema creation rights to approved publication schemas and its ownership rights to approved outputs. Keep unrelated writable data outside that role. Rehearse rejection of an unapproved relation and verify the original data remains intact.

## Cutover

1. Record the active Traefik frontend/API targets and a rollback route configuration. Stage the candidate on an approved preview hostname without publishing to live slices.
2. Freeze Python source edits, including the separate administration interface and direct writes. Quiesce Python publication and scheduling. Reject new submission, drain or explicitly cancel running work, verify its queue is empty, and record the last successful publication per scope.
3. After all writes stop, capture a fresh recovery backup and role inventory. Record the recovery point and checksum, verify a restore in isolation, and keep this backup separate from rehearsal data. Stop if verification fails.
4. Export the frozen Python catalog again in a read-only transaction. Apply approved migrations and import this export only after rehearsal succeeds. Compare every source by ID, coverage, provider, retrieval settings, filters, enabled and heavy flags, licensing and attribution against the active Go revisions. Check publication views and grants. Resolve discrepancies before switching, including existing IDs skipped by the importer. Retain the verified export for rollback.
5. Verify candidate API readiness, Clerk roles, the isolated worker queue, stage telemetry and capacity. Bring up the Go workers after the Python publisher is confirmed quiescent.
6. Switch the frontend and API together through Traefik. Keep Python read-only and enable Go edits only after catalog verification. Smoke-test sign-in, layer browse, an approved load, stage monitoring, and QGIS read connectivity. Record telemetry and run IDs.
7. Keep the prior Python images and configuration available during the rollback window. Review load outcomes, provider failures and reference grants before closing the window.

## Go worker downgrade and recovery

Never let an older Go worker claim unfinished executions from a newer, incompatible release. A worker that replaces a missing artifact without updating `last_modified` can associate the previous file's timestamp with new bytes. A compatible queue payload alone does not establish checkpoint compatibility.

1. Freeze submissions and scheduling, including retries initiated by operators. Keep the older image stopped. Record the worker image digests, queued and active job IDs, execution IDs and the last committed publication for each affected layer and state. Preserve the database and artifact volume together.
2. Drain work with the originating image or a verified compatible build. If interrupted, restart that build against the same queue and storage. Let River rescue abandoned jobs and Atlas reconcile terminal outcomes. For work that cannot finish, request cancellation through Atlas and wait for terminal confirmation. Never force a claim, edit checkpoint metadata or requeue an execution under the older image.
3. Stop the compatible workers. Check that no incompatible execution is nonterminal, no queued, scheduled, retryable or running job can redeliver it, and no publication transaction is active. Reconcile any uncertain commit against the database. Preserve committed slices, publication records, execution history, source revisions and artifact provenance. If an outcome is unclear, keep the downgrade blocked.
4. Verify the older image against the retained schema, configuration and committed data on an isolated restore. If compatible, start it alone, verify reads and reopen submissions. Submit any still-required failed or canceled load as a fresh execution after checking the installed publication. Otherwise keep the compatible build and escalate for owner review.

## Rollback

1. Freeze Go and Python source edits. Pause submission and scheduling. Quiesce Go workers and verify that no publication transaction is active. Preserve artifact, queue, execution and telemetry evidence.
2. Compare active Go source revisions and audit history against the frozen export. Reconcile additions, edits, retirements and disabled sources in Python through an approved procedure. Verify equivalent settings by ID and record the result. Keep both publishers and editors paused if any change cannot be represented safely.
3. Keep both routes in maintenance mode and pause direct readers, including QGIS. Keep committed additive migrations. Reconcile completed Go publications using their execution and publication records, and confirm each is readable by Python and QGIS. For incompatible data changes, recover the affected state slices from the verified backup under a separately approved recovery procedure.
4. Verify the recorded Python target through a private preview. Repeat health checks and representative Python and QGIS queries for every affected slice. Keep maintenance mode active on any discrepancy. Only after all checks pass, switch both Traefik routes back together, restore direct reads and repeat the smoke tests.
5. Resume Python publication, scheduling and edits only after the catalog and data checks pass. Record the restored version, state-slice exceptions and operator actions. Leave the Go candidate isolated for diagnosis and rehearse the next cutover against a fresh restore.
