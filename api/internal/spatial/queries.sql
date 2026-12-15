-- name: ClearStagedSource :exec
DELETE FROM atlas_etl.staged_features
WHERE execution_id = $1 AND attempt = $2 AND source_ordinal = $3;

-- name: CopyStagedFeatures :copyfrom
INSERT INTO atlas_etl.staged_features (execution_id, attempt, source_ordinal, clip_to_state, geometry, attributes, partition_scope, source_feature_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8);

-- name: PublicationTarget :one
SELECT d.id, d.publication_schema, d.publication_table, e.state,
       (e.federal_only OR EXISTS (
           SELECT 1 FROM atlas_etl.execution_sources es
           JOIN atlas_etl.source_revisions r ON r.id=es.source_revision_id
           WHERE es.execution_id=e.id AND r.state IS NULL
       ))::boolean AS federal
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

-- name: PublicationRelation :one
SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_class WHERE oid = to_regclass(sqlc.arg(qualified)::text)) AS present,
       EXISTS (SELECT 1 FROM atlas_etl.publication_relations AS r
               WHERE r.dataset_id = $1 AND r.relation_name = $2) AS registered,
       EXISTS (SELECT 1 FROM atlas_etl.publication_relations AS r
               WHERE r.dataset_id = $1 AND r.relation_name = $2
                 AND r.relation_oid = to_regclass(sqlc.arg(qualified)::text)) AS approved,
       EXISTS (SELECT 1 FROM atlas_etl.publication_relations AS r
               WHERE r.dataset_id = $1 AND r.relation_name = $2
                 AND r.relation_oid = to_regclass(sqlc.arg(qualified)::text)
                 AND r.allow_view_expansion) AS expandable;

-- name: RecordCreatedRelation :exec
INSERT INTO atlas_etl.publication_relations (dataset_id, relation_name, relation_oid, allow_view_expansion)
VALUES ($1, $2, to_regclass(sqlc.arg(qualified)::text), true);
