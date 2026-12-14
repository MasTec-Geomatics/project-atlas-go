-- +goose Up
-- Existing relations require explicit adoption. A name alone must never confer ownership.
CREATE TABLE atlas_etl.publication_relations (
    dataset_id bigint NOT NULL REFERENCES atlas_etl.datasets,
    relation_name text NOT NULL,
    relation_oid oid NOT NULL,
    PRIMARY KEY (dataset_id, relation_name),
    UNIQUE (relation_oid)
);
REVOKE ALL ON atlas_etl.publication_relations FROM PUBLIC;
