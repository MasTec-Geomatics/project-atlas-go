-- +goose Up
-- A generation is scoped to a permanent employee. Retain superseded
-- requests so a retry can recover its original receipt.
CREATE TABLE atlas_auth.database_operations (
    operation_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    generation bigint NOT NULL CHECK (generation>0),
    current_intent boolean NOT NULL DEFAULT true,
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id bigint REFERENCES atlas_auth.users,
    actor_link bigint REFERENCES atlas_auth.external_identities,
    key_hash bytea CHECK (octet_length(key_hash)=32),
    request_hash bytea CHECK (octet_length(request_hash)=32),
    action text NOT NULL CHECK (action IN ('create','assign','reset','disable','remove','reenable','setup','rotate')),
    urgent boolean NOT NULL,
    desired text NOT NULL CHECK (desired IN ('enabled','disabled','setup')),
    desired_group text NOT NULL CHECK (desired_group IN ('','reference_reader','reference_maintainer')),
    setup_until timestamptz,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','applied','uncertain','denied','failed')),
    next_check timestamptz NOT NULL DEFAULT clock_timestamp(),
    attempts integer NOT NULL DEFAULT 0,
    login text NOT NULL DEFAULT '',
    observed text NOT NULL DEFAULT 'unknown' CHECK (observed IN ('enabled','disabled','unknown','missing')),
    observed_group text NOT NULL DEFAULT '',
    inherited text[] NOT NULL DEFAULT '{}',
    drift boolean NOT NULL DEFAULT false,
    terminated boolean NOT NULL DEFAULT false,
    CHECK ((actor_id IS NOT NULL AND actor_link IS NOT NULL AND key_hash IS NOT NULL AND request_hash IS NOT NULL
        AND (actor_id=user_id)=(action IN ('setup','rotate'))) OR
        (actor_id IS NULL AND actor_link IS NULL AND key_hash IS NULL AND request_hash IS NULL AND action='disable')),
    CHECK ((action IN ('disable','remove') AND urgent AND desired='disabled' AND desired_group='')
        OR (action='reset' AND urgent AND desired='setup')
        OR (action='assign' AND desired IN ('enabled','setup') AND (NOT urgent OR desired='setup'))
        OR (action IN ('create','reenable') AND NOT urgent AND desired='setup')
        OR (action IN ('setup','rotate') AND NOT urgent AND desired='enabled')),
    UNIQUE (user_id,generation),
    UNIQUE (actor_id,key_hash)
);
CREATE UNIQUE INDEX database_current ON atlas_auth.database_operations(user_id) WHERE current_intent;
CREATE INDEX database_due ON atlas_auth.database_operations(urgent DESC,next_check) WHERE current_intent;
CREATE TRIGGER retain_database_operations BEFORE DELETE OR TRUNCATE ON atlas_auth.database_operations
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

-- A priority flag cannot turn an unapproved group change into a
-- revocation. Compare against the immediately preceding applied generation.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.check_revocation() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF NOT EXISTS (
        SELECT FROM atlas_auth.database_operations p
        WHERE p.user_id=NEW.user_id AND p.generation=NEW.generation-1
            AND p.state='applied' AND p.desired<>'disabled' AND NOT p.drift
            AND ((NEW.action='reset' AND NEW.desired_group=p.desired_group)
              OR (NEW.action='assign' AND (NEW.desired_group=''
                  OR (p.desired_group='reference_maintainer' AND NEW.desired_group='reference_reader'))))
    ) THEN
        RAISE EXCEPTION 'invalid revocation' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.check_revocation() FROM PUBLIC;
CREATE TRIGGER check_revocation BEFORE INSERT ON atlas_auth.database_operations
    FOR EACH ROW WHEN (NEW.urgent AND NEW.action IN ('assign','reset'))
    EXECUTE FUNCTION atlas_auth.check_revocation();

CREATE VIEW atlas_auth.database_suspensions AS
    SELECT operation_id,user_id,state FROM atlas_auth.external_effects
    WHERE kind='database_suspension' WITH LOCAL CHECK OPTION;

-- Lock the same employee as the worker and requests. Suspension survives
-- reactivation. Multiple outstanding suspensions can be confirmed together
-- only after verified containment.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.suspend_database(employee bigint, correlation uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    prior atlas_auth.database_operations%ROWTYPE;
    op uuid;
BEGIN
    PERFORM pg_advisory_xact_lock(28006,hashint8(employee));
    UPDATE atlas_auth.database_operations SET current_intent=false
        WHERE user_id=employee AND current_intent RETURNING * INTO prior;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    INSERT INTO atlas_auth.database_operations(user_id,generation,action,urgent,desired,desired_group)
        VALUES(employee,prior.generation+1,'disable',true,'disabled','') RETURNING operation_id INTO op;
    INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,outcome,
        reason_code,correlation_id,safe_changes)
    VALUES('service','database_control','employee',employee::text,'database_disable','pending',
        'containment',op,jsonb_build_object('before',prior.desired,'after','disabled','cause',correlation));
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.suspend_database(bigint,uuid) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.enqueue_suspension() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    PERFORM atlas_auth.suspend_database(NEW.user_id,NEW.operation_id);
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.enqueue_suspension() FROM PUBLIC;
CREATE TRIGGER enqueue_suspension AFTER INSERT ON atlas_auth.external_effects
    FOR EACH ROW WHEN (NEW.kind='database_suspension') EXECUTE FUNCTION atlas_auth.enqueue_suspension();
