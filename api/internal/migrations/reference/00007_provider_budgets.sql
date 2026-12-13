-- +goose Up
CREATE TABLE atlas_etl.provider_budgets (
    provider_id bigint PRIMARY KEY REFERENCES atlas_etl.providers,
    next_request_at timestamptz NOT NULL
);
