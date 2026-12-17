-- Local owner on reference, after both River migrations. Restrict database
-- access without changing any inherited layer, view or style grants.
REVOKE ALL ON DATABASE atlas, reference FROM PUBLIC;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'reference_reader') THEN
        CREATE ROLE reference_reader NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'reference_maintainer') THEN
        CREATE ROLE reference_maintainer NOLOGIN;
    END IF;
END
$$;

GRANT CONNECT ON DATABASE reference TO reference_reader, reference_maintainer,
    atlas_iam_worker, atlas_iam_executor, atlas_etl_worker;
GRANT TEMPORARY ON DATABASE reference TO atlas_etl_worker;

-- Each consumer operates its own River tables. Neither owns migration history.
GRANT USAGE ON SCHEMA atlas_jobs TO atlas_etl_worker;
GRANT SELECT, INSERT, UPDATE, DELETE ON atlas_jobs.river_job, atlas_jobs.river_queue,
    atlas_jobs.river_leader, atlas_jobs.river_notification TO atlas_etl_worker;
GRANT USAGE ON SEQUENCE atlas_jobs.river_job_id_seq, atlas_jobs.river_notification_id_seq TO atlas_etl_worker;
GRANT USAGE ON SCHEMA atlas_iam_jobs TO atlas_iam_worker;
GRANT SELECT, INSERT, UPDATE, DELETE ON atlas_iam_jobs.river_job, atlas_iam_jobs.river_queue,
    atlas_iam_jobs.river_leader, atlas_iam_jobs.river_notification TO atlas_iam_worker;
GRANT USAGE ON SEQUENCE atlas_iam_jobs.river_job_id_seq, atlas_iam_jobs.river_notification_id_seq TO atlas_iam_worker;

-- Pinned catalog reads, stage and execution bookkeeping, scheduled checks.
GRANT USAGE ON SCHEMA atlas_etl TO atlas_etl_worker;
GRANT SELECT ON atlas_etl.datasets, atlas_etl.providers, atlas_etl.sources,
    atlas_etl.source_revisions, atlas_etl.execution_sources, atlas_etl.stage_artifacts TO atlas_etl_worker;
GRANT SELECT, UPDATE ON atlas_etl.executions TO atlas_etl_worker;
GRANT SELECT, INSERT ON atlas_etl.artifacts, atlas_etl.publications, atlas_etl.publication_relations,
    atlas_etl.source_check_targets, atlas_etl.source_check_probes, atlas_etl.source_observations TO atlas_etl_worker;
GRANT SELECT, INSERT, UPDATE ON atlas_etl.stage_runs, atlas_etl.provider_budgets,
    atlas_etl.source_check_batches, atlas_etl.source_check_schedule TO atlas_etl_worker;
GRANT SELECT, INSERT, DELETE ON atlas_etl.staged_features TO atlas_etl_worker;
GRANT SELECT, INSERT, UPDATE, DELETE ON atlas_etl.artifact_checkpoints,
    atlas_etl.http_artifact_cache, atlas_etl.resource_cache TO atlas_etl_worker;

-- Preserve restricted projections. Set defaults only for new loader objects.
DO $$
DECLARE
    layer_schema text;
BEGIN
    FOREACH layer_schema IN ARRAY ARRAY['boundaries','hydro','cultural','environment','energy',
        'utilities','land','soils','transportation','storage'] LOOP
        EXECUTE format('GRANT USAGE, CREATE ON SCHEMA %I TO atlas_etl_worker', layer_schema);
        EXECUTE format('GRANT USAGE ON SCHEMA %I TO reference_reader, reference_maintainer', layer_schema);
        EXECUTE format('ALTER DEFAULT PRIVILEGES FOR ROLE atlas_etl_worker IN SCHEMA %I
            GRANT SELECT ON TABLES TO reference_reader', layer_schema);
        EXECUTE format('ALTER DEFAULT PRIVILEGES FOR ROLE atlas_etl_worker IN SCHEMA %I
            GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO reference_maintainer', layer_schema);
    END LOOP;
    IF has_database_privilege('atlas_etl_worker', 'atlas', 'CONNECT')
        OR has_database_privilege('atlas_iam_executor', 'atlas', 'CONNECT')
        OR EXISTS (
            SELECT FROM pg_roles WHERE rolname IN ('atlas_iam','atlas_iam_authority','atlas_iam_worker_authority')
            AND has_database_privilege(oid, 'reference', 'CONNECT,CREATE,TEMPORARY')
        )
        OR EXISTS (
            SELECT FROM pg_roles WHERE rolname IN ('atlas_iam_worker','atlas_iam_executor')
            AND (has_schema_privilege(oid, 'atlas_jobs', 'USAGE,CREATE')
                OR has_schema_privilege(oid, 'atlas_etl', 'USAGE,CREATE'))
        )
        OR EXISTS (
            SELECT FROM pg_roles WHERE rolname IN ('atlas_etl_worker','atlas_api','atlas_iam','atlas_iam_executor')
            AND has_schema_privilege(oid, 'atlas_iam_jobs', 'USAGE,CREATE')
        )
    THEN
        RAISE EXCEPTION 'unexpected cross-database or worker privileges';
    END IF;
END
$$;
