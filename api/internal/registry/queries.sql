-- name: CreateSource :one
INSERT INTO atlas_etl.sources (dataset_id, provider_id) VALUES ($1, $2)
RETURNING id;

-- name: LockSource :one
SELECT s.active_revision_id, p.request_policy
FROM atlas_etl.sources s JOIN atlas_etl.providers p ON s.provider_id = p.id
WHERE s.id=$1 AND s.retired_at IS NULL
FOR UPDATE OF s;

-- name: InsertRevision :one
INSERT INTO atlas_etl.source_revisions (
    source_id, revision_number, revision_author, configuration, retrieval_fingerprint, state, enabled, restored_from
)
VALUES (
    sqlc.arg(source_id),
    (SELECT COALESCE(max(r.revision_number), 0) + 1 FROM atlas_etl.source_revisions r WHERE r.source_id = sqlc.arg(source_id)),
    sqlc.arg(actor), sqlc.arg(configuration), sqlc.arg(fingerprint),
    sqlc.narg(state), sqlc.arg(enabled), sqlc.narg(restored_from)
)
RETURNING *;

-- name: SetActiveRevision :exec
UPDATE atlas_etl.sources SET active_revision_id = $2 WHERE id = $1;

-- name: GetRevision :one
SELECT * FROM atlas_etl.source_revisions WHERE source_id = $1 AND id = $2;

-- name: SourceHistory :many
SELECT * FROM atlas_etl.source_revisions WHERE source_id = $1 ORDER BY revision_number DESC;

-- name: LockLegacyImport :exec
SELECT pg_advisory_xact_lock(804732691205::bigint);

-- name: FindLegacySource :one
SELECT id FROM atlas_etl.sources WHERE legacy_source_id = $1;

-- name: CreateLegacyProvider :exec
INSERT INTO atlas_etl.providers (slug, name, request_policy) VALUES ($1, $2, $3)
ON CONFLICT (slug) DO NOTHING;

-- name: LegacyProviderID :one
SELECT id FROM atlas_etl.providers WHERE slug = $1;

-- name: CreateLegacyDataset :exec
INSERT INTO atlas_etl.datasets (publication_schema, publication_table) VALUES ($1, $2)
ON CONFLICT (publication_schema, publication_table) DO NOTHING;

-- name: LegacyDatasetID :one
SELECT id FROM atlas_etl.datasets WHERE publication_schema = $1 AND publication_table = $2;

-- name: CreateLegacySource :one
INSERT INTO atlas_etl.sources (dataset_id, provider_id, legacy_source_id) VALUES ($1, $2, $3)
RETURNING id;
