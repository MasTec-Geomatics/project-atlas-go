-- +goose Up
ALTER TABLE atlas_etl.artifact_checkpoints
    ADD COLUMN source_part text NOT NULL DEFAULT '',
    DROP CONSTRAINT artifact_checkpoints_pkey,
    ADD PRIMARY KEY (execution_id, source_revision_id, source_part);
