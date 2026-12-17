-- +goose Up
-- Leave prior generations unknown. Never infer them from employee versions.
ALTER TABLE atlas_auth.users ADD COLUMN deactivation_id uuid;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION atlas_auth.version_employee() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    operation uuid;
BEGIN
    NEW.version := OLD.version + 1;
    NEW.updated_at := clock_timestamp();
    -- The provider holds this per-employee lock until the network call ends.
    -- Direct status updates must respect the same barrier as API requests.
    IF OLD.status<>'active' AND NEW.status='active' THEN
        IF NOT pg_try_advisory_xact_lock(-OLD.id) THEN
            RAISE EXCEPTION 'provider revocation in progress' USING ERRCODE='55P03';
        END IF;
        NEW.deactivation_id := NULL;
    END IF;
    IF OLD.status='inactive' AND NEW.status='active' THEN
        NEW.authentication_cutoff := greatest(NEW.authentication_cutoff, clock_timestamp());
    END IF;
    IF (OLD.name, OLD.email, OLD.status, OLD.authentication_cutoff)
        IS DISTINCT FROM (NEW.name, NEW.email, NEW.status, NEW.authentication_cutoff) THEN
        UPDATE atlas_auth.enrollments SET state='expired' WHERE user_id=OLD.id
            AND state IN ('pending','sent','ambiguous','proved','awaiting_approval');
    END IF;
    IF OLD.status='active' AND NEW.status<>'active' THEN
        operation := coalesce(nullif(current_setting('atlas.iam_correlation',true),'')::uuid,gen_random_uuid());
        NEW.deactivation_id := operation;
        INSERT INTO atlas_auth.external_effects(operation_id,user_id,kind)
        VALUES (operation,OLD.id,'database_suspension'), (operation,OLD.id,'provider_revocation');
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.version_employee() FROM PUBLIC;
