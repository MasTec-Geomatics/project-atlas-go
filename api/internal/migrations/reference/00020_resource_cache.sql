-- +goose Up
-- One transfer can serve many revisions and state jobs. This index is only
-- a lookup hint. Each consumer verifies the referenced content independently.
CREATE TABLE atlas_etl.resource_cache (
    resource_digest bytea PRIMARY KEY CHECK (octet_length(resource_digest) = 32),
    artifact_digest bytea NOT NULL REFERENCES atlas_etl.artifacts,
    draft_state text CHECK (draft_state ~ '^[A-Z]{2}$'),
    strong_etag text CHECK (octet_length(strong_etag) BETWEEN 2 AND 4096),
    last_modified timestamptz,
    acquired_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (draft_state IS NULL OR strong_etag IS NOT NULL)
);
