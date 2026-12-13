-- +goose Up
CREATE TABLE atlas_etl.http_artifact_cache (
    source_revision_id bigint NOT NULL REFERENCES atlas_etl.source_revisions,
    endpoint_digest bytea NOT NULL CHECK (octet_length(endpoint_digest) = 32),
    artifact_digest bytea NOT NULL REFERENCES atlas_etl.artifacts,
    strong_etag text NOT NULL CHECK (octet_length(strong_etag) BETWEEN 2 AND 4096),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (source_revision_id, endpoint_digest)
);
