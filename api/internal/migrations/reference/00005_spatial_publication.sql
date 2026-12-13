-- +goose Up
CREATE SCHEMA IF NOT EXISTS boundaries;
CREATE SCHEMA IF NOT EXISTS hydro;
CREATE SCHEMA IF NOT EXISTS cultural;
CREATE SCHEMA IF NOT EXISTS environment;
CREATE SCHEMA IF NOT EXISTS energy;
CREATE SCHEMA IF NOT EXISTS utilities;
CREATE SCHEMA IF NOT EXISTS land;
CREATE SCHEMA IF NOT EXISTS soils;
CREATE SCHEMA IF NOT EXISTS transportation;
CREATE SCHEMA IF NOT EXISTS storage;

CREATE TABLE atlas_etl.staged_features (
    execution_id bigint NOT NULL REFERENCES atlas_etl.executions,
    attempt integer NOT NULL CHECK (attempt > 0),
    source_ordinal integer NOT NULL CHECK (source_ordinal > 0),
    clip_to_state boolean NOT NULL,
    geometry jsonb NOT NULL CHECK (jsonb_typeof(geometry) = 'object'),
    attributes jsonb NOT NULL CHECK (jsonb_typeof(attributes) = 'object')
);
CREATE INDEX staged_features_execution ON atlas_etl.staged_features (execution_id, attempt, source_ordinal);

CREATE TABLE atlas_etl.publications (
    execution_id bigint PRIMARY KEY REFERENCES atlas_etl.executions,
    dataset_id bigint NOT NULL REFERENCES atlas_etl.datasets,
    state text NOT NULL,
    row_count bigint NOT NULL CHECK (row_count > 0),
    published_at timestamptz NOT NULL DEFAULT now()
);
