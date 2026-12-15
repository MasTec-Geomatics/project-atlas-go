-- name: LockAdmissionCandidate :one
SELECT status
FROM atlas_etl.executions
WHERE id = sqlc.arg(execution_id) AND job_id = sqlc.arg(job_id)
  AND status IN ('queued','running') AND cancel_requested_at IS NULL
FOR NO KEY UPDATE;

-- name: QueueForRetry :exec
-- The caller holds the owner or candidate row lock and has verified the job.
UPDATE atlas_etl.executions SET status = 'queued' WHERE id = $1 AND status = 'running';

-- name: LockLoadAdmission :exec
SELECT pg_advisory_xact_lock(hashtextextended('atlas-reference-load-admission', 0));

-- name: AdmissionLoads :many
-- Use immutable pinned endpoints. A later Heavy designation can only increase
-- protection for an existing plan. Count each load once, regardless of sources.
SELECT e.id,
       array_agg(DISTINCT COALESCE(pinned.configuration->>'endpoint',''))::text[] AS endpoints,
       bool_or(COALESCE(pinned.configuration->>'heavy','false')::boolean
            OR COALESCE(latest.configuration->>'heavy','false')::boolean)::boolean AS heavy
FROM atlas_etl.executions e
LEFT JOIN atlas_etl.execution_sources es ON es.execution_id = e.id
LEFT JOIN atlas_etl.source_revisions pinned ON pinned.id = es.source_revision_id
LEFT JOIN atlas_etl.sources s ON s.id = pinned.source_id
LEFT JOIN atlas_etl.source_revisions latest ON latest.id = s.active_revision_id
WHERE e.id = sqlc.arg(candidate)
   OR (e.status = 'running' AND e.job_id = ANY(sqlc.arg(running_jobs)::bigint[]))
GROUP BY e.id;

-- name: PendingBoundary :one
-- Match the state being loaded. Outlines have no prerequisites and counties
-- only wait on outlines, so even a mixed batch cannot form a dependency cycle.
SELECT EXISTS (
    SELECT 1 FROM atlas_etl.executions candidate
    JOIN atlas_etl.datasets target ON target.id=candidate.dataset_id
    JOIN atlas_etl.executions pending ON pending.state=candidate.state
    JOIN atlas_etl.datasets boundary ON boundary.id=pending.dataset_id
    WHERE candidate.id=$1 AND pending.status IN ('queued','running','reconciling')
      AND boundary.publication_schema='boundaries'
      AND NOT (target.publication_schema='boundaries' AND target.publication_table='states')
      AND (boundary.publication_table='states'
           OR (boundary.publication_table='counties' AND candidate.id<>pending.id
               AND candidate.configuration_snapshot::text LIKE '%{county}%'))
);
