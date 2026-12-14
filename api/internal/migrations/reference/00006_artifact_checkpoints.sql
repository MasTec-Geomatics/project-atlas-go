-- +goose Up
CREATE TABLE atlas_etl.artifact_checkpoints (
    execution_id bigint NOT NULL REFERENCES atlas_etl.executions,
    source_revision_id bigint NOT NULL REFERENCES atlas_etl.source_revisions,
    artifact_digest bytea NOT NULL REFERENCES atlas_etl.artifacts,
    PRIMARY KEY (execution_id, source_revision_id)
);

ALTER TABLE atlas_etl.stage_runs
    ADD COLUMN source_ordinal integer NOT NULL DEFAULT 0 CHECK (source_ordinal >= 0),
    DROP CONSTRAINT stage_runs_execution_id_stage_attempt_key,
    ADD CONSTRAINT stage_runs_source_attempt_key UNIQUE (execution_id, stage, attempt, source_ordinal);
