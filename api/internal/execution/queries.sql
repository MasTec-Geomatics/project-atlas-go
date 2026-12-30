-- name: SelectRevisions :many
SELECT r.id, r.source_id, r.retrieval_fingerprint, r.configuration,
       s.provider_id, p.request_policy
FROM atlas_etl.source_revisions r
JOIN atlas_etl.sources s ON s.id = r.source_id AND s.active_revision_id = r.id
JOIN atlas_etl.providers p ON p.id = s.provider_id
WHERE s.dataset_id = sqlc.arg(dataset_id)
  AND s.retired_at IS NULL
  AND r.enabled
  AND (
    (NOT sqlc.arg(federal_only)::boolean AND r.state = sqlc.arg(state)::text)
    OR (r.state IS NULL AND (
       sqlc.arg(federal_only)::boolean OR NOT EXISTS (
          SELECT 1 FROM atlas_etl.sources local_source
          JOIN atlas_etl.source_revisions local_revision
            ON local_revision.id = local_source.active_revision_id
          WHERE local_source.dataset_id = s.dataset_id
            AND local_source.retired_at IS NULL
            AND local_revision.enabled
            AND local_revision.state = sqlc.arg(state)::text
       )
    ))
  )
ORDER BY r.source_id;

-- name: InsertExecution :one
INSERT INTO atlas_etl.executions (dataset_id, state, federal_only, requested_by, configuration_snapshot)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: InsertExecutionSource :exec
INSERT INTO atlas_etl.execution_sources (execution_id, source_revision_id, ordinal)
VALUES ($1, $2, $3);

-- name: AttachJob :exec
UPDATE atlas_etl.executions SET job_id = $2 WHERE id = $1;

-- name: LockExecution :one
SELECT status, job_id FROM atlas_etl.executions WHERE id = $1 FOR NO KEY UPDATE;

-- name: MarkCanceled :exec
UPDATE atlas_etl.executions
SET cancel_requested_at = COALESCE(cancel_requested_at, now()),
    finished_at = now(), status = 'canceled'
WHERE id = $1;

-- name: RequestCancellation :exec
UPDATE atlas_etl.executions
SET cancel_requested_at = COALESCE(cancel_requested_at, now())
WHERE id = $1;

-- name: ClaimExecution :one
UPDATE atlas_etl.executions
SET started_at = COALESCE(started_at, now()), status = 'running', owner_attempt = owner_attempt + 1
WHERE id = sqlc.arg(execution_id) AND job_id = sqlc.arg(job_id)
  AND status IN ('queued', 'running')
  AND cancel_requested_at IS NULL
RETURNING dataset_id, state, federal_only, configuration_snapshot, owner_attempt;

-- name: LockOwnedExecution :one
SELECT (cancel_requested_at IS NOT NULL)::boolean AS cancellation_requested
FROM atlas_etl.executions
WHERE id = sqlc.arg(execution_id) AND job_id = sqlc.arg(job_id)
  AND status = 'running' AND owner_attempt = sqlc.arg(attempt)
FOR NO KEY UPDATE;

-- name: FinishOwnedExecution :exec
UPDATE atlas_etl.executions
SET status = sqlc.arg(status), finished_at = now(), failure_category = sqlc.narg(failure_category)
WHERE id = sqlc.arg(execution_id) AND job_id = sqlc.arg(job_id)
  AND status = 'running' AND owner_attempt = sqlc.arg(attempt);

-- name: InspectExecution :one
SELECT job_id, status, (cancel_requested_at IS NOT NULL)::boolean AS cancellation_requested
FROM atlas_etl.executions WHERE id = $1;

-- name: MarkUnclaimedCanceled :execrows
UPDATE atlas_etl.executions
SET status = 'canceled', finished_at = now()
WHERE id = sqlc.arg(execution_id) AND job_id = sqlc.arg(job_id)
  AND status IN ('queued','running')
  AND cancel_requested_at IS NOT NULL;

-- name: BatchTargets :many
-- Preflight only. Submit validates pinned revisions again in the transaction.
SELECT d.id AS dataset_id, d.publication_schema, d.publication_table,
       COALESCE(r.state, '')::text AS state, r.configuration
FROM atlas_etl.datasets d
JOIN atlas_etl.sources s ON d.id = s.dataset_id
JOIN atlas_etl.source_revisions r ON r.id = s.active_revision_id
WHERE s.retired_at IS NULL AND r.enabled
ORDER BY d.id, s.id;

-- name: ActiveLoadScopes :many
SELECT dataset_id, state FROM atlas_etl.executions
WHERE status IN ('queued','running','reconciling');

-- name: RecentExecutions :many
SELECT DISTINCT ON (d.publication_schema, d.publication_table, e.state, e.federal_only)
       e.id, d.publication_schema, d.publication_table, e.state, e.federal_only,
       CASE WHEN e.status='running' AND f.failure_category IS NOT NULL THEN 'queued'
            ELSE e.status END::text AS status,
       CASE WHEN s.stage='transform' AND s.output->>'operation'='transforming'
            THEN 'transforming' ELSE COALESCE(s.stage, '') END::text AS current_stage,
       s.progress_done, s.progress_total, p.row_count,
       (e.status='succeeded' AND p.execution_id IS NULL AND EXISTS (
           SELECT 1 FROM atlas_etl.stage_runs r WHERE r.execution_id=e.id AND r.attempt=e.owner_attempt
             AND r.stage='publish' AND r.status='succeeded' AND r.output @> '{"empty":true,"publication":"skipped"}'::jsonb
       ))::boolean AS empty_coverage,
       COALESCE(f.failure_category, e.failure_category) AS failure_category,
       COALESCE(e.started_at, e.created_at)::timestamptz AS started_at,
       e.finished_at, COALESCE(c.source_version, '')::text AS source_version
FROM atlas_etl.executions e
JOIN atlas_etl.datasets d ON d.id=e.dataset_id
LEFT JOIN atlas_etl.publications p ON p.execution_id=e.id
-- Preserve the installed file order. Services have an empty position,
-- shares have no version and are excluded from the list.
LEFT JOIN LATERAL (
    SELECT string_agg(COALESCE(ac.strong_etag,
            to_char(ac.last_modified AT TIME ZONE 'UTC','Dy, DD Mon YYYY HH24:MI:SS "GMT"'), ''),
            '; ' ORDER BY es.ordinal) AS source_version
    FROM atlas_etl.execution_sources es
    JOIN atlas_etl.source_revisions r ON r.id=es.source_revision_id
    LEFT JOIN atlas_etl.artifact_checkpoints ac
        ON ac.execution_id=es.execution_id AND ac.source_revision_id=es.source_revision_id
        AND ac.source_part='' AND r.configuration->>'adapter'='http'
    WHERE es.execution_id=p.execution_id AND r.configuration->>'adapter'<>'goanywhere'
    HAVING count(ac.strong_etag) + count(ac.last_modified) > 0
) c ON e.status='succeeded'
LEFT JOIN LATERAL (
    SELECT stage, output, progress_done, progress_total FROM atlas_etl.stage_runs
    WHERE execution_id=e.id AND attempt=e.owner_attempt AND status='running'
    ORDER BY id DESC LIMIT 1
) s ON e.status='running'
LEFT JOIN LATERAL (
    SELECT failure_category FROM atlas_etl.stage_runs
    WHERE execution_id=e.id AND attempt=e.owner_attempt AND status='failed'
    ORDER BY id DESC LIMIT 1
) f ON (e.status IN ('queued','running') AND s.stage IS NULL AND e.cancel_requested_at IS NULL)
    OR e.failure_category='pipeline_preparation_failed'
ORDER BY d.publication_schema, d.publication_table, e.state, e.federal_only,
         (e.status IN ('queued','running','reconciling')) DESC, e.id DESC;

-- name: ReconciliationCandidates :many
SELECT id, job_id
FROM atlas_etl.executions
WHERE id > $1 AND status IN ('queued','running','reconciling') AND job_id IS NOT NULL
ORDER BY id LIMIT 200;

-- name: ReconcileExecution :execrows
UPDATE atlas_etl.executions
SET status = $3, failure_category = $4,
    finished_at = now()
WHERE id = $1 AND job_id = $2 AND status IN ('queued','running','reconciling');

-- name: FinishOpenStages :exec
UPDATE atlas_etl.stage_runs
SET status = $2, failure_category = $3, finished_at = now()
WHERE execution_id = $1 AND status = 'running';

-- name: ClearStagedFeatures :exec
DELETE FROM atlas_etl.staged_features WHERE execution_id = $1;

-- name: HasPublication :one
SELECT EXISTS (SELECT 1 FROM atlas_etl.publications WHERE execution_id = $1);

-- name: InstalledPublication :one
SELECT p.execution_id, e.federal_only
FROM atlas_etl.publications p JOIN atlas_etl.executions e ON e.id = p.execution_id
WHERE p.dataset_id = $1 AND p.state = $2
ORDER BY p.published_at DESC, p.execution_id DESC LIMIT 1;
