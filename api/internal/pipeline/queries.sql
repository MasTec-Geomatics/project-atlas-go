-- name: GetCheckpoint :one
SELECT a.digest, a.size_bytes, c.strong_etag, c.last_modified
FROM atlas_etl.artifact_checkpoints c JOIN atlas_etl.artifacts a ON a.digest = c.artifact_digest
WHERE c.execution_id = $1 AND c.source_revision_id = $2 AND c.source_part = $3;

-- name: RegisterArtifact :exec
INSERT INTO atlas_etl.artifacts (digest, size_bytes, manifest) VALUES ($1, $2, $3)
ON CONFLICT (digest) DO NOTHING;

-- name: SaveCheckpoint :exec
INSERT INTO atlas_etl.artifact_checkpoints (execution_id, source_revision_id, artifact_digest, source_part, strong_etag, last_modified) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (execution_id, source_revision_id, source_part) DO UPDATE
SET artifact_digest = EXCLUDED.artifact_digest, strong_etag = EXCLUDED.strong_etag, last_modified = EXCLUDED.last_modified;

-- name: StartStage :one
INSERT INTO atlas_etl.stage_runs (execution_id, stage, attempt, status, input, trace_id, source_ordinal)
SELECT e.id, sqlc.arg(stage)::text, e.owner_attempt, 'running', sqlc.arg(input)::jsonb, sqlc.narg(trace_id)::text, sqlc.arg(source_ordinal)::integer
FROM atlas_etl.executions e
WHERE e.id = sqlc.arg(execution_id) AND e.owner_attempt = sqlc.arg(attempt)
  AND e.status = 'running' AND e.cancel_requested_at IS NULL
FOR SHARE
RETURNING id;

-- name: FinishStage :exec
UPDATE atlas_etl.stage_runs
SET status = $2, finished_at = now(), output = $3, failure_category = $4
WHERE id = $1 AND status = 'running';

-- name: TryLockProvider :one
SELECT pg_try_advisory_lock(hashtextextended('atlas-provider-' || sqlc.arg(provider_id)::bigint::text, 0))::boolean;

-- name: UnlockProvider :one
SELECT pg_advisory_unlock(hashtextextended('atlas-provider-' || sqlc.arg(provider_id)::bigint::text, 0));

-- name: ProviderDelay :one
SELECT b.request_pending,
       greatest(0, ceil(extract(epoch FROM b.next_request_at - clock_timestamp()) * 1000))::bigint AS millis
FROM atlas_etl.provider_budgets b WHERE b.provider_id=$1;

-- name: BeginProviderRequest :exec
INSERT INTO atlas_etl.provider_budgets (provider_id, next_request_at, request_pending)
VALUES (sqlc.arg(provider_id), clock_timestamp() + sqlc.arg(milliseconds)::bigint * interval '1 millisecond', true)
ON CONFLICT (provider_id) DO UPDATE SET next_request_at =
    greatest(atlas_etl.provider_budgets.next_request_at, EXCLUDED.next_request_at), request_pending = true;

-- name: FinishProviderRequest :exec
UPDATE atlas_etl.provider_budgets
SET next_request_at = greatest(next_request_at, clock_timestamp() + sqlc.arg(milliseconds)::bigint * interval '1 millisecond'),
    request_pending = false
WHERE provider_id = sqlc.arg(provider_id);

-- name: ReadHTTPCache :one
SELECT a.digest, a.size_bytes, c.strong_etag
FROM atlas_etl.http_artifact_cache c JOIN atlas_etl.artifacts a ON a.digest = c.artifact_digest
WHERE c.source_revision_id = $1 AND c.endpoint_digest = $2;

-- name: UpdateHTTPCache :exec
INSERT INTO atlas_etl.http_artifact_cache (source_revision_id, endpoint_digest, artifact_digest, strong_etag)
VALUES ($1, $2, $3, $4)
ON CONFLICT (source_revision_id, endpoint_digest) DO UPDATE SET
artifact_digest=EXCLUDED.artifact_digest, strong_etag=EXCLUDED.strong_etag, updated_at=now();

-- name: UpdateStageProgress :exec
-- Transform includes both ZIP extraction and GDAL. Its transient operation
-- identifies the units of the counters until FinishStage writes the result.
UPDATE atlas_etl.stage_runs AS s
SET progress_done = sqlc.narg(progress_done), progress_total = sqlc.narg(progress_total),
    output = jsonb_build_object('operation', sqlc.arg(operation)::text)
WHERE s.id = sqlc.arg(id) AND s.status = 'running'
  AND EXISTS (
      SELECT 1 FROM atlas_etl.executions e
      WHERE e.id = s.execution_id AND e.owner_attempt = s.attempt
        AND e.status = 'running' AND e.cancel_requested_at IS NULL
  );

-- name: InspectionProvider :one
SELECT request_policy FROM atlas_etl.providers WHERE id = $1;

-- name: ReadResource :one
SELECT a.digest, a.size_bytes, c.strong_etag, c.last_modified, c.draft_state,
       EXISTS(SELECT 1 FROM atlas_etl.executions e
              WHERE e.id = sqlc.arg(execution_id) AND e.created_at <= c.acquired_at) AS pending
FROM atlas_etl.resource_cache c JOIN atlas_etl.artifacts a ON a.digest = c.artifact_digest
WHERE c.resource_digest = sqlc.arg(resource_digest);

-- name: SaveResource :exec
INSERT INTO atlas_etl.resource_cache(resource_digest, artifact_digest, draft_state, strong_etag, last_modified)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (resource_digest) DO UPDATE SET
    artifact_digest = EXCLUDED.artifact_digest, draft_state = EXCLUDED.draft_state,
    strong_etag = EXCLUDED.strong_etag, last_modified = EXCLUDED.last_modified,
    acquired_at = clock_timestamp();

-- name: RecoveryArtifacts :many
SELECT DISTINCT c.artifact_digest FROM atlas_etl.artifact_checkpoints c
JOIN atlas_etl.executions e ON e.id = c.execution_id
WHERE e.status IN ('queued', 'running', 'reconciling')
UNION
SELECT DISTINCT s.artifact_digest FROM atlas_etl.stage_artifacts s
JOIN atlas_etl.stage_runs r ON r.id = s.stage_run_id
JOIN atlas_etl.executions e ON e.id = r.execution_id
WHERE e.status IN ('queued', 'running', 'reconciling');

-- name: InvalidateCheckpoint :exec
DELETE FROM atlas_etl.artifact_checkpoints
WHERE execution_id = $1 AND source_revision_id = $2 AND source_part = $3 AND artifact_digest = $4;

-- name: InvalidateResource :exec
DELETE FROM atlas_etl.resource_cache WHERE resource_digest = $1 AND artifact_digest = $2;

-- name: InvalidateHTTPCache :exec
DELETE FROM atlas_etl.http_artifact_cache WHERE source_revision_id = $1 AND endpoint_digest = $2 AND artifact_digest = $3;
