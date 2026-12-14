-- +goose Up
ALTER TABLE atlas_etl.source_revisions
    ADD COLUMN restored_from bigint,
    ADD CONSTRAINT restored_revision_belongs_to_source
        FOREIGN KEY (source_id, restored_from) REFERENCES atlas_etl.source_revisions (source_id, id);
