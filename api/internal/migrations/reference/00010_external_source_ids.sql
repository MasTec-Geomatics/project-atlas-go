-- +goose Up
CREATE SEQUENCE atlas_etl.api_source_ids AS bigint START WITH 1099511627776 MAXVALUE 9007199254740991;
ALTER TABLE atlas_etl.sources ADD COLUMN api_source_id bigint;
UPDATE atlas_etl.sources SET api_source_id = COALESCE(legacy_source_id, id);
ALTER TABLE atlas_etl.sources
    ALTER COLUMN api_source_id SET NOT NULL,
    ALTER COLUMN api_source_id SET DEFAULT nextval('atlas_etl.api_source_ids'),
    ADD CONSTRAINT sources_api_id_unique UNIQUE (api_source_id),
    ADD CONSTRAINT sources_api_id_safe CHECK (api_source_id BETWEEN 1 AND 9007199254740991);
