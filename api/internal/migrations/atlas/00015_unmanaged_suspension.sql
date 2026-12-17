-- +goose Up
-- Serialize the upgrade with deactivation, provisioning and worker execution.
SELECT pg_advisory_xact_lock(28004);
LOCK TABLE atlas_auth.database_operations IN SHARE MODE;
ALTER TABLE atlas_auth.external_effects DROP CONSTRAINT external_effects_state_check,
    ADD CONSTRAINT external_effects_state_check CHECK (
        state IN ('pending','confirmed') OR (kind='database_suspension' AND state='not_applicable'));

-- Only absence of all account history proves there is nothing to suspend.
-- A broken or missing current intent after provisioning remains unresolved.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.classify_suspension() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF TG_OP='UPDATE' THEN
        IF OLD.state='not_applicable' OR NEW.state='not_applicable' THEN
            RAISE EXCEPTION 'invalid suspension transition' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    PERFORM pg_advisory_xact_lock(28006,hashint8(NEW.user_id));
    IF NOT EXISTS (SELECT FROM atlas_auth.database_operations WHERE user_id=NEW.user_id) THEN
        NEW.state := 'not_applicable';
        INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,
            outcome,reason_code,correlation_id,safe_changes)
        VALUES('service','database_control','employee',NEW.user_id::text,'database_disable',
            NEW.state,'no_managed_account',NEW.operation_id,jsonb_build_object('after',NEW.state));
    ELSIF NEW.state<>'pending' THEN
        RAISE EXCEPTION 'managed suspension requires verification' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.classify_suspension() FROM PUBLIC;

-- The old worker could also mark an unmanaged effect confirmed without
-- contacting reference. Correct both legacy outcomes and preserve evidence.
WITH corrected AS (
    UPDATE atlas_auth.external_effects e SET state='not_applicable'
    FROM atlas_auth.external_effects previous
    WHERE e.kind='database_suspension' AND (e.operation_id,e.user_id,e.kind)=
        (previous.operation_id,previous.user_id,previous.kind)
        AND NOT EXISTS (SELECT FROM atlas_auth.database_operations d WHERE d.user_id=e.user_id)
    RETURNING e.operation_id,e.user_id,previous.state AS prior
)
INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,
    outcome,reason_code,correlation_id,safe_changes)
SELECT 'service','database_control','employee',user_id::text,'database_disable',
    'not_applicable','no_managed_account',operation_id,jsonb_build_object('before',prior,'after','not_applicable')
FROM corrected;

CREATE TRIGGER classify_suspension BEFORE INSERT OR UPDATE OF state ON atlas_auth.external_effects
    FOR EACH ROW WHEN (NEW.kind='database_suspension') EXECUTE FUNCTION atlas_auth.classify_suspension();
CREATE OR REPLACE TRIGGER enqueue_suspension AFTER INSERT ON atlas_auth.external_effects
    FOR EACH ROW WHEN (NEW.kind='database_suspension' AND NEW.state='pending')
    EXECUTE FUNCTION atlas_auth.enqueue_suspension();
