-- +goose Up
ALTER TABLE atlas_etl.artifact_checkpoints ADD COLUMN strong_etag text;

CREATE TABLE atlas_etl.source_check_batches (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    requested_by text NOT NULL,
    queued_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','succeeded','failed')),
    total integer NOT NULL DEFAULT 0 CHECK (total >= 0),
    job_id bigint UNIQUE
);

CREATE UNIQUE INDEX one_active_source_check
ON atlas_etl.source_check_batches ((1)) WHERE status IN ('queued','running');

CREATE TABLE atlas_etl.source_observations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    batch_id bigint NOT NULL REFERENCES atlas_etl.source_check_batches,
    execution_id bigint NOT NULL REFERENCES atlas_etl.executions,
    checked_at timestamptz NOT NULL DEFAULT now(),
    availability text NOT NULL CHECK (availability IN ('available','unavailable','unknown')),
    version_state text NOT NULL CHECK (version_state IN ('changed','unchanged','unknown')),
    failure_category text,
    UNIQUE (batch_id, execution_id)
);
CREATE INDEX source_observation_by_execution ON atlas_etl.source_observations (execution_id, id DESC);

CREATE TABLE atlas_etl.source_check_targets (
    batch_id bigint NOT NULL REFERENCES atlas_etl.source_check_batches,
    execution_id bigint NOT NULL REFERENCES atlas_etl.executions,
    PRIMARY KEY (batch_id, execution_id)
);

CREATE TABLE atlas_etl.source_check_schedule (
    singleton boolean PRIMARY KEY CHECK (singleton),
    next_check_at timestamptz NOT NULL
);
