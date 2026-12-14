-- +goose Up
ALTER TABLE atlas_etl.executions
    ADD COLUMN owner_attempt integer NOT NULL DEFAULT 0 CHECK (owner_attempt >= 0);
