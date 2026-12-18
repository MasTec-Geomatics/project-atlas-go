-- +goose Up
-- On retained development volumes disconnect the old queue and executor.
-- Preserve their history, individual logins, group grants and the ETL queue.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regnamespace('atlas_iam_jobs') IS NOT NULL AND to_regrole('atlas_iam_worker') IS NOT NULL THEN
        REVOKE ALL ON ALL TABLES IN SCHEMA atlas_iam_jobs FROM atlas_iam_worker;
        REVOKE ALL ON ALL SEQUENCES IN SCHEMA atlas_iam_jobs FROM atlas_iam_worker;
        REVOKE ALL ON SCHEMA atlas_iam_jobs FROM atlas_iam_worker;
        REVOKE CONNECT ON DATABASE reference FROM atlas_iam_worker;
    END IF;

    IF to_regclass('atlas_iam.binding') IS NOT NULL THEN
        -- Installing this target required a cluster administrator. Retire
        -- its privileged functions with that same authority, without CASCADE.
        DROP FUNCTION IF EXISTS atlas_iam.apply_change(bigint,uuid,bigint,text,text,text),
            atlas_iam.drain(bigint,uuid), atlas_iam.inspect(bigint), atlas_iam.trusted();
        IF to_regrole('atlas_iam_executor') IS NOT NULL THEN
            REVOKE ALL ON SCHEMA atlas_iam FROM atlas_iam_executor;
            REVOKE CONNECT ON DATABASE reference FROM atlas_iam_executor;
        END IF;
    END IF;
END $$;
-- +goose StatementEnd
