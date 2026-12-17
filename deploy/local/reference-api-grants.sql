-- Run on reference after the ETL and River migrations.
GRANT CONNECT ON DATABASE reference TO atlas_api;
GRANT USAGE ON SCHEMA atlas_etl, atlas_jobs TO atlas_api;
GRANT USAGE ON SEQUENCE atlas_etl.api_source_ids, atlas_jobs.river_job_id_seq TO atlas_api;

-- Source catalog and immutable revisions.
GRANT SELECT ON atlas_etl.providers, atlas_etl.datasets, atlas_etl.sources,
    atlas_etl.source_revisions TO atlas_api;
GRANT INSERT (publication_schema, publication_table) ON atlas_etl.datasets TO atlas_api;
GRANT INSERT (dataset_id, provider_id), UPDATE (active_revision_id) ON atlas_etl.sources TO atlas_api;
GRANT INSERT (source_id, revision_number, revision_author, configuration,
    retrieval_fingerprint, state, enabled, restored_from) ON atlas_etl.source_revisions TO atlas_api;

-- Load history, submission and cancellation.
GRANT SELECT ON atlas_etl.executions, atlas_etl.execution_sources, atlas_etl.publications,
    atlas_etl.artifact_checkpoints, atlas_etl.stage_runs TO atlas_api;
GRANT INSERT (dataset_id, state, federal_only, requested_by, configuration_snapshot),
    UPDATE (job_id, cancel_requested_at, finished_at, status) ON atlas_etl.executions TO atlas_api;
GRANT INSERT (execution_id, source_revision_id, ordinal) ON atlas_etl.execution_sources TO atlas_api;
GRANT UPDATE (status, failure_category, finished_at) ON atlas_etl.stage_runs TO atlas_api;
GRANT SELECT (execution_id), DELETE ON atlas_etl.staged_features TO atlas_api;

-- Manual source checks and status.
GRANT SELECT ON atlas_etl.source_check_batches, atlas_etl.source_check_targets,
    atlas_etl.source_observations TO atlas_api;
GRANT INSERT (requested_by), UPDATE (job_id, total, status, finished_at)
    ON atlas_etl.source_check_batches TO atlas_api;
GRANT INSERT (batch_id, execution_id) ON atlas_etl.source_check_targets TO atlas_api;

-- River updates kind on enqueue conflicts and the other fields on cancellation.
GRANT SELECT, INSERT (id, args, created_at, kind, max_attempts, metadata, priority,
    queue, scheduled_at, state, tags, unique_key, unique_states),
    UPDATE (kind, state, finalized_at, metadata) ON atlas_jobs.river_job TO atlas_api;
