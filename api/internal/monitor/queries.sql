-- name: StartBatch :one
INSERT INTO atlas_etl.source_check_batches (requested_by) VALUES ($1)
ON CONFLICT DO NOTHING RETURNING id;

-- name: ActiveBatch :one
SELECT id FROM atlas_etl.source_check_batches WHERE status IN ('queued','running');

-- name: AttachBatchJob :exec
UPDATE atlas_etl.source_check_batches SET job_id=$2,
    total=(SELECT count(*)::integer FROM atlas_etl.source_check_targets WHERE batch_id=$1)
WHERE id=$1;

-- name: CheckBatch :one
SELECT id, status, total, job_id FROM atlas_etl.source_check_batches WHERE id=$1;

-- name: MarkChecking :exec
UPDATE atlas_etl.source_check_batches SET status='running', total=$2 WHERE id=$1 AND status IN ('queued','running');

-- name: CompleteBatch :exec
UPDATE atlas_etl.source_check_batches SET status=$2, finished_at=now() WHERE id=$1 AND status IN ('queued','running');

-- name: InstalledExecutions :many
SELECT DISTINCT ON (e.dataset_id, e.state)
  e.id, e.dataset_id, d.publication_schema, d.publication_table, e.state, e.federal_only,
  e.configuration_snapshot, p.published_at
FROM atlas_etl.publications p JOIN atlas_etl.executions e ON e.id=p.execution_id
JOIN atlas_etl.datasets d ON d.id=e.dataset_id
ORDER BY e.dataset_id,e.state,p.published_at DESC,e.id DESC;

-- name: InstalledValidator :one
SELECT strong_etag, last_modified FROM atlas_etl.artifact_checkpoints
WHERE execution_id=$1 AND source_revision_id=$2 AND source_part='';

-- name: RecordObservation :exec
INSERT INTO atlas_etl.source_observations (batch_id,execution_id,availability,version_state,failure_category)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (batch_id,execution_id) DO NOTHING;

-- name: BatchEvents :many
SELECT o.id, d.publication_schema, d.publication_table, e.state
FROM atlas_etl.source_observations o JOIN atlas_etl.executions e ON e.id=o.execution_id
JOIN atlas_etl.datasets d ON d.id=e.dataset_id
WHERE o.batch_id=$1 AND o.id>$2 ORDER BY o.id;

-- name: LatestObservation :one
SELECT checked_at,availability,version_state,failure_category,
       (COALESCE((SELECT v.version_state FROM atlas_etl.source_observations v
                  WHERE v.execution_id=$1 AND v.version_state <> 'unknown'
                  ORDER BY v.id DESC LIMIT 1), 'unknown') = 'changed')::boolean AS update_available
FROM atlas_etl.source_observations WHERE execution_id=$1 ORDER BY id DESC LIMIT 1;

-- name: PinCheckTargets :exec
INSERT INTO atlas_etl.source_check_targets (batch_id,execution_id)
SELECT $1, pinned.id FROM (
    SELECT DISTINCT ON (e.dataset_id,e.state) e.id
    FROM atlas_etl.publications p JOIN atlas_etl.executions e ON e.id=p.execution_id
    ORDER BY e.dataset_id,e.state,p.published_at DESC,e.id DESC
) pinned;

-- name: PendingTargets :many
SELECT e.id, e.dataset_id, e.state, e.federal_only, e.configuration_snapshot
FROM atlas_etl.source_check_targets t JOIN atlas_etl.executions e ON e.id=t.execution_id
WHERE t.batch_id=$1 AND NOT EXISTS (
    SELECT 1 FROM atlas_etl.source_observations o WHERE o.batch_id=t.batch_id AND o.execution_id=t.execution_id
)
ORDER BY e.id;

-- name: CountTargets :one
SELECT count(*)::integer FROM atlas_etl.source_check_targets WHERE batch_id=$1;

-- name: LastCompletedCheck :one
SELECT max(finished_at)::timestamptz FROM atlas_etl.source_check_batches WHERE status='succeeded';

-- name: EnsureCheckSchedule :exec
INSERT INTO atlas_etl.source_check_schedule (singleton,next_check_at) VALUES (true, now())
ON CONFLICT (singleton) DO NOTHING;

-- name: AdvanceCheckSchedule :execrows
UPDATE atlas_etl.source_check_schedule
SET next_check_at = now() + sqlc.arg(interval_seconds)::bigint * interval '1 second'
WHERE singleton AND next_check_at <= now();

-- name: VerifiedModeHistory :many
-- A late check against an older publication cannot supersede a newer verified load.
SELECT DISTINCT ON (e.dataset_id, e.state, e.federal_only)
       d.publication_schema, d.publication_table, e.state, e.federal_only,
       o.version_state, o.checked_at, p.published_at
FROM atlas_etl.source_observations o
JOIN atlas_etl.publications p ON p.execution_id = o.execution_id
JOIN atlas_etl.executions e ON e.id = p.execution_id
JOIN atlas_etl.datasets d ON d.id = e.dataset_id
WHERE o.version_state IN ('changed','unchanged')
  AND o.availability = 'available' AND o.failure_category IS NULL
ORDER BY e.dataset_id, e.state, e.federal_only,
         p.published_at DESC, e.id DESC, o.checked_at DESC, o.id DESC;

-- name: BatchProbe :one
SELECT strong_etag, last_modified, failure_category
FROM atlas_etl.source_check_probes WHERE batch_id=$1 AND resource_digest=$2;

-- name: SaveBatchProbe :exec
INSERT INTO atlas_etl.source_check_probes
    (batch_id, resource_digest, strong_etag, last_modified, failure_category)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (batch_id, resource_digest) DO NOTHING;
