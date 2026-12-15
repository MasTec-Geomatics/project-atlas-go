-- +goose Up
-- File version checks can compare timestamps without granting cache reuse.
ALTER TABLE atlas_etl.artifact_checkpoints ADD COLUMN last_modified timestamptz;

-- River can resume an interrupted batch. Reuse the original header result,
-- including failures, only within that scan and provider policy.
CREATE TABLE atlas_etl.source_check_probes (
    batch_id bigint NOT NULL REFERENCES atlas_etl.source_check_batches ON DELETE CASCADE,
    resource_digest bytea NOT NULL CHECK (octet_length(resource_digest) = 32),
    strong_etag text NOT NULL CHECK (octet_length(strong_etag) <= 4096),
    last_modified timestamptz,
    failure_category text NOT NULL,
    PRIMARY KEY (batch_id, resource_digest)
);
