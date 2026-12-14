-- +goose Up
-- Persist ownership before sending a request so losing its session cannot
-- silently discard an unrecorded Retry-After.
ALTER TABLE atlas_etl.provider_budgets
    ADD COLUMN request_pending boolean NOT NULL DEFAULT false;
