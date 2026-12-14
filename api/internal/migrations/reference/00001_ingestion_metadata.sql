-- +goose Up
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE SCHEMA atlas_etl;
CREATE SCHEMA atlas_jobs;
REVOKE ALL ON SCHEMA atlas_etl, atlas_jobs FROM PUBLIC;

CREATE TABLE atlas_etl.providers (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug text NOT NULL UNIQUE CHECK (slug ~ '^[a-z][a-z0-9_-]*$'),
    name text NOT NULL CHECK (btrim(name) <> ''),
    request_policy jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(request_policy) = 'object')
);

CREATE TABLE atlas_etl.datasets (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    publication_schema text NOT NULL CHECK (publication_schema ~ '^[a-z][a-z0-9_]{0,62}$'),
    publication_table text NOT NULL CHECK (publication_table ~ '^[a-z][a-z0-9_]{0,62}$'),
    UNIQUE (publication_schema, publication_table)
);

CREATE TABLE atlas_etl.sources (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    dataset_id bigint NOT NULL REFERENCES atlas_etl.datasets,
    provider_id bigint NOT NULL REFERENCES atlas_etl.providers,
    legacy_source_id bigint UNIQUE,
    active_revision_id bigint,
    retired_at timestamptz
);

CREATE TABLE atlas_etl.source_revisions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source_id bigint NOT NULL REFERENCES atlas_etl.sources,
    revision_number integer NOT NULL CHECK (revision_number > 0),
    revision_author text NOT NULL CHECK (btrim(revision_author) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    configuration jsonb NOT NULL CHECK (jsonb_typeof(configuration) = 'object'),
    retrieval_fingerprint bytea NOT NULL CHECK (octet_length(retrieval_fingerprint) = 32),
    UNIQUE (source_id, revision_number),
    UNIQUE (source_id, id)
);

ALTER TABLE atlas_etl.sources ADD CONSTRAINT active_revision_belongs_to_source
    FOREIGN KEY (id, active_revision_id) REFERENCES atlas_etl.source_revisions (source_id, id);

-- +goose StatementBegin
CREATE FUNCTION atlas_etl.reject_revision_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'source revisions are immutable';
END
$$;
-- +goose StatementEnd
CREATE TRIGGER source_revision_immutable BEFORE UPDATE OR DELETE ON atlas_etl.source_revisions
    FOR EACH ROW EXECUTE FUNCTION atlas_etl.reject_revision_mutation();

CREATE TABLE atlas_etl.executions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    dataset_id bigint NOT NULL REFERENCES atlas_etl.datasets,
    state text NOT NULL CHECK (state IN (
        'AL','AK','AZ','AR','CA','CO','CT','DE','DC','FL','GA','HI','ID','IL','IN','IA','KS',
        'KY','LA','ME','MD','MA','MI','MN','MS','MO','MT','NE','NV','NH','NJ','NM','NY','NC',
        'ND','OH','OK','OR','PA','RI','SC','SD','TN','TX','UT','VT','VA','WA','WV','WI','WY'
    )),
    federal_only boolean NOT NULL DEFAULT false,
    requested_by text NOT NULL CHECK (btrim(requested_by) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    cancel_requested_at timestamptz,
    job_id bigint UNIQUE,
    status text NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'running', 'reconciling', 'succeeded', 'failed', 'canceled')),
    configuration_snapshot jsonb NOT NULL CHECK (jsonb_typeof(configuration_snapshot) = 'object'),
    failure_category text,
    CHECK ((finished_at IS NULL) = (status IN ('queued', 'running', 'reconciling')))
);

CREATE UNIQUE INDEX one_active_publication_per_slice
    ON atlas_etl.executions (dataset_id, state)
    WHERE status IN ('queued', 'running', 'reconciling');
CREATE INDEX recent_executions_per_mode
    ON atlas_etl.executions (dataset_id, state, federal_only, created_at DESC, id DESC);

CREATE TABLE atlas_etl.execution_sources (
    execution_id bigint NOT NULL REFERENCES atlas_etl.executions,
    source_revision_id bigint NOT NULL REFERENCES atlas_etl.source_revisions,
    ordinal integer NOT NULL CHECK (ordinal > 0),
    PRIMARY KEY (execution_id, source_revision_id),
    UNIQUE (execution_id, ordinal)
);

CREATE TABLE atlas_etl.stage_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    execution_id bigint NOT NULL REFERENCES atlas_etl.executions,
    stage text NOT NULL CHECK (stage IN ('plan','extract','persist','transform','stage','validate','publish','record')),
    attempt integer NOT NULL CHECK (attempt > 0),
    status text NOT NULL CHECK (status IN ('running','succeeded','failed','canceled')),
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    input jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(input) = 'object'),
    output jsonb CHECK (jsonb_typeof(output) = 'object'),
    progress_done bigint CHECK (progress_done >= 0),
    progress_total bigint CHECK (progress_total >= 0),
    failure_category text,
    trace_id text CHECK (trace_id ~ '^[0-9a-f]{32}$'),
    CHECK ((finished_at IS NULL) = (status = 'running')),
    UNIQUE (execution_id, stage, attempt)
);

CREATE TABLE atlas_etl.artifacts (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
    manifest jsonb NOT NULL CHECK (jsonb_typeof(manifest) = 'object'),
    verified_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE atlas_etl.stage_artifacts (
    stage_run_id bigint NOT NULL REFERENCES atlas_etl.stage_runs,
    artifact_digest bytea NOT NULL REFERENCES atlas_etl.artifacts,
    PRIMARY KEY (stage_run_id, artifact_digest)
);
