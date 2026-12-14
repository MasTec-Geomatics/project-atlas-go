-- name: ClearStagedSource :exec
DELETE FROM atlas_etl.staged_features
WHERE execution_id = $1 AND attempt = $2 AND source_ordinal = $3;

-- name: CopyStagedFeatures :copyfrom
INSERT INTO atlas_etl.staged_features (execution_id, attempt, source_ordinal, clip_to_state, geometry, attributes, partition_scope, source_feature_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8);

-- name: PublicationTarget :one
SELECT d.id, d.publication_schema, d.publication_table, e.state
FROM atlas_etl.executions e JOIN atlas_etl.datasets d ON d.id = e.dataset_id
WHERE e.id = $1 AND e.owner_attempt = $2 AND e.status = 'running' AND e.cancel_requested_at IS NULL;

-- name: InsertPublication :exec
INSERT INTO atlas_etl.publications (execution_id, dataset_id, state, row_count)
VALUES ($1, $2, $3, $4);

-- name: ClearStagedExecution :exec
DELETE FROM atlas_etl.staged_features WHERE execution_id = $1 AND attempt = $2;

-- name: LockStagingOwner :one
SELECT id FROM atlas_etl.executions
WHERE id = $1 AND owner_attempt = $2 AND status='running' AND cancel_requested_at IS NULL
FOR SHARE;
