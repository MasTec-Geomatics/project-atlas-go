-- +goose Up
ALTER TABLE atlas_etl.staged_features
    ADD COLUMN partition_scope bigint,
    ADD COLUMN source_feature_id text,
    ADD CONSTRAINT staged_partition_identity CHECK (
        (partition_scope IS NULL) = (source_feature_id IS NULL)
    );
