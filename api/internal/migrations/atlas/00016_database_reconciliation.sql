-- +goose Up
-- Old pending commands may already have committed on the other database.
ALTER TABLE atlas_auth.database_operations
    ADD COLUMN termination_receipt boolean NOT NULL DEFAULT false,
    ADD COLUMN recovery text NOT NULL DEFAULT '' CHECK (recovery IN
        ('','inspect_grant','inspect_revoked','verify_suspension','verify_reenable','review_binding','generation_exhausted'));

UPDATE atlas_auth.database_operations SET termination_receipt=true
    WHERE state='applied' AND terminated AND desired='disabled';
UPDATE atlas_auth.database_operations SET recovery='inspect_grant'
    WHERE NOT urgent AND action IN ('create','assign','reenable') AND state IN ('pending','failed');

-- The API and runtime worker may only append consecutive generations.
-- A jump requires the owner routine below, which can only create a disable.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.check_database_generation() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    prior bigint;
BEGIN
    PERFORM pg_advisory_xact_lock(28006,hashint8(NEW.user_id));
    SELECT coalesce(max(generation),0) INTO prior FROM atlas_auth.database_operations
        WHERE user_id=NEW.user_id;
    IF NEW.generation-1 <> prior AND NOT (
        NEW.generation>prior AND NEW.action='disable' AND NEW.actor_id IS NULL
        AND current_user=pg_get_userbyid((SELECT relowner FROM pg_class WHERE oid=TG_RELID))
    ) THEN
        RAISE EXCEPTION 'invalid database generation' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.check_database_generation() FROM PUBLIC;
CREATE TRIGGER check_database_generation BEFORE INSERT ON atlas_auth.database_operations
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.check_database_generation();

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.reconcile_suspension(intent uuid, retained bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    employee bigint;
    prior bigint;
    replacement uuid;
BEGIN
    SELECT user_id INTO STRICT employee FROM atlas_auth.database_operations WHERE operation_id=intent;
    PERFORM pg_advisory_xact_lock_shared(28004);
    PERFORM pg_advisory_xact_lock(28006,hashint8(employee));
    UPDATE atlas_auth.database_operations SET current_intent=false
        WHERE operation_id=intent AND current_intent AND urgent AND action IN ('disable','remove')
          AND desired='disabled' AND desired_group='' AND state IN ('pending','failed')
          AND retained>=generation AND retained<9223372036854775807
        RETURNING generation INTO STRICT prior;
    INSERT INTO atlas_auth.database_operations(user_id,generation,action,urgent,desired,desired_group)
        VALUES(employee,retained+1,'disable',true,'disabled','') RETURNING operation_id INTO replacement;
    INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,outcome,
        reason_code,correlation_id,safe_changes)
    VALUES('service','database_control','employee',employee::text,'database_disable','pending',
        'generation_reconciled',replacement,jsonb_build_object('prior_operation',intent,
            'atlas_generation',prior,'reference_generation',retained,'replacement_generation',retained+1));
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.reconcile_suspension(uuid,bigint) FROM PUBLIC;
