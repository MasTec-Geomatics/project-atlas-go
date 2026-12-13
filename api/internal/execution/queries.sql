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
SELECT status, job_id FROM atlas_etl.executions WHERE id = $1 FOR UPDATE;

-- name: MarkCanceled :exec
UPDATE atlas_etl.executions
SET cancel_requested_at = COALESCE(cancel_requested_at, now()),
    finished_at = now(), status = 'canceled'
WHERE id = $1;

-- name: RequestCancellation :exec
UPDATE atlas_etl.executions
SET cancel_requested_at = COALESCE(cancel_requested_at, now())
WHERE id = $1;
