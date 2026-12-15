-- name: CreateSource :one
INSERT INTO atlas_etl.sources (dataset_id, provider_id) VALUES ($1, $2)
RETURNING id;

-- name: LockSource :one
SELECT s.api_source_id, s.active_revision_id, p.request_policy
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

-- name: LockDatasetNames :exec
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
INSERT INTO atlas_etl.sources (dataset_id, provider_id, legacy_source_id, api_source_id) VALUES ($1, $2, $3, sqlc.arg(api_source_id))
RETURNING id;

-- name: CatalogLayers :many
SELECT d.publication_schema, d.publication_table, bool_or(r.state IS NULL AND r.enabled) AS has_federal,
       COALESCE(array_agg(DISTINCT r.state ORDER BY r.state)
           FILTER (WHERE r.enabled AND r.state IS NOT NULL), '{}')::text[] AS state_codes
FROM atlas_etl.datasets d
JOIN atlas_etl.sources s ON s.dataset_id = d.id
JOIN atlas_etl.source_revisions r ON r.id = s.active_revision_id
WHERE s.retired_at IS NULL
GROUP BY d.publication_schema, d.publication_table
ORDER BY d.publication_schema, d.publication_table;

-- name: CatalogSources :many
SELECT s.id, s.api_source_id, d.publication_schema, d.publication_table,
       r.configuration, r.state, r.enabled, r.created_at, r.id AS revision_id
FROM atlas_etl.sources s
JOIN atlas_etl.datasets d ON d.id = s.dataset_id
JOIN atlas_etl.source_revisions r ON r.id = s.active_revision_id
WHERE s.retired_at IS NULL
ORDER BY d.publication_schema, d.publication_table, r.state NULLS FIRST, s.id;

-- name: ActiveSource :one
SELECT s.id, s.api_source_id, d.publication_schema, d.publication_table,
       r.configuration, r.state, r.enabled, r.created_at, r.id AS revision_id
FROM atlas_etl.sources s
JOIN atlas_etl.datasets d ON d.id = s.dataset_id
JOIN atlas_etl.source_revisions r ON r.id = s.active_revision_id
WHERE s.api_source_id = $1 AND s.retired_at IS NULL;

-- name: ProvidersForHost :many
SELECT id FROM atlas_etl.providers
WHERE EXISTS (
    SELECT 1 FROM jsonb_array_elements_text(request_policy->'allowed_hosts') AS names(hostname)
    WHERE lower(names.hostname) = lower(sqlc.arg(host)::text)
) ORDER BY id LIMIT 2;

-- name: DatasetNames :many
SELECT publication_table FROM atlas_etl.datasets WHERE publication_schema = $1;
