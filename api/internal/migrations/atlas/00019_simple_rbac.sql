-- +goose Up
-- Preserve the existing graph, audit history and user IDs. Versions 13–18
-- were development-only and may exist on retained local volumes. Stop old
-- writers and drain their connections before applying this migration.
CREATE SCHEMA atlas_auth_archive;
REVOKE ALL ON SCHEMA atlas_auth_archive FROM PUBLIC;

-- +goose StatementBegin
DO $$
DECLARE
    principal name;
    item record;
BEGIN
    FOR principal IN SELECT rolname FROM pg_roles
        WHERE rolname IN ('atlas_iam','atlas_iam_worker','atlas_iam_authority','atlas_iam_worker_authority')
    LOOP
        EXECUTE format('REVOKE ALL ON ALL TABLES IN SCHEMA atlas_auth, audit FROM %I', principal);
        EXECUTE format('REVOKE ALL ON ALL FUNCTIONS IN SCHEMA atlas_auth, audit FROM %I', principal);
        EXECUTE format('REVOKE ALL ON SCHEMA atlas_auth, audit FROM %I', principal);
        EXECUTE format('REVOKE CONNECT ON DATABASE atlas FROM %I', principal);
    END LOOP;

    -- Remove only our old triggers. Retain direct-change auditing, status
    -- enforcement, immutable history and last-administrator constraints.
    FOR item IN
        SELECT tgname, n.nspname, r.relname
        FROM pg_trigger t JOIN pg_proc p ON t.tgfoid=p.oid
        JOIN pg_class r ON r.oid=t.tgrelid JOIN pg_namespace n ON n.oid=r.relnamespace
        WHERE n.nspname IN ('atlas_auth','audit') AND p.pronamespace='atlas_auth'::regnamespace
          AND p.proname IN ('guard_iam_write','seal_operation','capture_revocation',
                'capture_superseded_invitation','record_provider_attempt','enqueue_suspension',
                'classify_suspension','check_revocation','check_database_generation')
    LOOP
        EXECUTE format('DROP TRIGGER %I ON %I.%I', item.tgname, item.nspname, item.relname);
    END LOOP;

    DROP VIEW IF EXISTS atlas_auth.database_suspensions, atlas_auth.provider_revocations;
    DROP FUNCTION IF EXISTS atlas_auth.guard_iam_write(), atlas_auth.seal_operation(),
        atlas_auth.capture_revocation(), atlas_auth.capture_superseded_invitation(),
        atlas_auth.record_provider_attempt(), atlas_auth.enqueue_suspension(),
        atlas_auth.classify_suspension(), atlas_auth.check_revocation(),
        atlas_auth.check_database_generation(), atlas_auth.suspend_database(bigint,uuid),
        atlas_auth.reconcile_suspension(uuid,bigint), atlas_auth.hold_restored(bigint,uuid),
        atlas_auth.approve_transaction(text,integer,bytea,jsonb), atlas_auth.require_approval(),
        atlas_auth.authorized_operation(uuid), atlas_auth.check_iam_login(name),
        audit.deny_policy(bigint,text,text,bigint,bigint,text,text);
    IF to_regclass('atlas_auth.database_operations') IS NOT NULL THEN
        DROP FUNCTION IF EXISTS atlas_auth.operation_binding(atlas_auth.database_operations);
    END IF;
END $$;
-- +goose StatementEnd

-- enforce_status already blocks cutoff rollback, advances the cutoff and
-- removes assignments on deactivation. Also invalidate sessions from the gap.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION atlas_auth.version_employee() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    NEW.version := OLD.version + 1;
    NEW.updated_at := clock_timestamp();
    IF OLD.status='inactive' AND NEW.status='active' THEN
        NEW.authentication_cutoff := greatest(NEW.authentication_cutoff, NEW.updated_at);
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

-- Keep the last administrator constraint without writing recovery history.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION atlas_auth.check_policy() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (TABLE atlas_auth.policy_activation) AND (
        NOT EXISTS (TABLE atlas_auth.bootstrap)
        OR NOT EXISTS (
            SELECT FROM atlas_auth.users
            WHERE (authentication_cutoff IS NULL OR (isfinite(authentication_cutoff) AND authentication_cutoff <= clock_timestamp()))
              AND atlas_auth.full_admin(id)
        )
    ) THEN
        RAISE EXCEPTION 'activated policy requires a sealed bootstrap and a full administrator'
            USING ERRCODE = '23514', CONSTRAINT = 'retain_full_admin';
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

DROP TRIGGER record_seed_assignment ON atlas_auth.user_roles;
DROP FUNCTION atlas_auth.record_seed_assignment();
ALTER TABLE atlas_auth.seed_assignments SET SCHEMA atlas_auth_archive;
ALTER TABLE atlas_auth.seed_permissions SET SCHEMA atlas_auth_archive;
ALTER TABLE atlas_auth.recovery_seal SET SCHEMA atlas_auth_archive;

-- No live query reads or dispatches from these tables. Move rather than
-- copy to preserve every prior row and its constraints in one transaction.
ALTER TABLE atlas_auth.policy_receipts SET SCHEMA atlas_auth_archive;
ALTER TABLE atlas_auth.lifecycle_receipts SET SCHEMA atlas_auth_archive;
ALTER TABLE atlas_auth.enrollments SET SCHEMA atlas_auth_archive;
ALTER TABLE atlas_auth.external_effects SET SCHEMA atlas_auth_archive;
ALTER TABLE IF EXISTS atlas_auth.database_operations SET SCHEMA atlas_auth_archive;
ALTER TABLE IF EXISTS atlas_auth.database_authorizations SET SCHEMA atlas_auth_archive;
ALTER TABLE IF EXISTS atlas_auth.transaction_approvals SET SCHEMA atlas_auth_archive;
ALTER TABLE IF EXISTS atlas_auth.provider_retries SET SCHEMA atlas_auth_archive;
