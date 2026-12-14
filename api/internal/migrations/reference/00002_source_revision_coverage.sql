-- +goose Up
ALTER TABLE atlas_etl.source_revisions
    ADD COLUMN enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN state text CHECK (state IN (
        'AL','AK','AZ','AR','CA','CO','CT','DE','DC','FL','GA','HI','ID','IL','IN','IA','KS',
        'KY','LA','ME','MD','MA','MI','MN','MS','MO','MT','NE','NV','NH','NJ','NM','NY','NC',
        'ND','OH','OK','OR','PA','RI','SC','SD','TN','TX','UT','VT','VA','WA','WV','WI','WY'
    ));
