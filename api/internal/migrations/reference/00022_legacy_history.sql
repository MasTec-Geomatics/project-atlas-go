-- +goose Up
-- Preserve the Python histories in place. Never translate their IDs into
-- execution or publication IDs. OFFSET 0 makes both projections read-only.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('public.load_runs') IS NOT NULL THEN
        CREATE VIEW atlas_etl.legacy_load_runs WITH (security_invoker = true) AS
        SELECT id AS legacy_load_id, layer, state, federal_only, status,
               stage, progress_done, progress_total, rows_loaded, started_at,
               finished_at, source_version, source_signature, error IS NOT NULL AS has_error
        FROM public.load_runs
        OFFSET 0;
        REVOKE ALL ON atlas_etl.legacy_load_runs FROM PUBLIC;
    END IF;

    -- Python source checks have neither a load FK nor a recorded mode.
    -- An installed version alone cannot identify the load that was checked.
    IF to_regclass('public.source_checks') IS NOT NULL THEN
        CREATE VIEW atlas_etl.legacy_source_checks WITH (security_invoker = true) AS
        SELECT id AS legacy_check_id, layer, state, checked_at, installed_version,
               source_version, source_signature, update_available, error IS NOT NULL AS has_error
        FROM public.source_checks
        OFFSET 0;
        REVOKE ALL ON atlas_etl.legacy_source_checks FROM PUBLIC;
    END IF;
END
$$;
-- +goose StatementEnd
