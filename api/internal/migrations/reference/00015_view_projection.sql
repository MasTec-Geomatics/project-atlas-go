-- +goose Up
-- Adopting a state view does not authorize revealing future attributes.
ALTER TABLE atlas_etl.publication_relations
    ADD COLUMN allow_view_expansion boolean NOT NULL DEFAULT false;
