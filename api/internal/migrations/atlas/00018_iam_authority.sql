-- +goose Up
-- One independent login attests one live transaction. Losing this cache
-- on restart fails closed. Never restore approvals from an operation row.
CREATE UNLOGGED TABLE atlas_auth.transaction_approvals (
    backend integer NOT NULL,
    xid text NOT NULL,
    digest bytea NOT NULL,
    login name NOT NULL,
    decision jsonb NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (login,backend)
);
CREATE INDEX transaction_expiry ON atlas_auth.transaction_approvals(expires_at);

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.approve_transaction(tx text, pid integer, proof bytea, command jsonb)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    principal name;
BEGIN
    IF session_user='atlas_iam_authority' AND command->>'Scope' IN ('policy','lifecycle','manager','provider','audit') THEN
        principal:='atlas_iam';
    ELSIF session_user='atlas_iam_worker_authority' AND command->>'Scope' IN ('credential','execute','provider','audit') THEN
        principal:='atlas_iam_worker';
    ELSE
        RAISE EXCEPTION 'invalid approval principal' USING ERRCODE='42501';
    END IF;
    DELETE FROM atlas_auth.transaction_approvals WHERE expires_at<clock_timestamp();
    INSERT INTO atlas_auth.transaction_approvals(backend,xid,digest,login,decision,expires_at)
        VALUES(pid,tx,proof,principal,command,clock_timestamp()+interval '90 seconds')
        ON CONFLICT (login,backend) DO UPDATE SET xid=excluded.xid,digest=excluded.digest,
            decision=excluded.decision,expires_at=excluded.expires_at;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.approve_transaction(text,integer,bytea,jsonb) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.require_approval() RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    result jsonb;
BEGIN
    SELECT decision INTO result FROM atlas_auth.transaction_approvals
    WHERE backend=pg_backend_pid() AND xid=pg_current_xact_id()::text AND login=session_user
      AND digest=sha256(convert_to(current_setting('atlas.approval_nonce',true),'UTF8'))
      AND expires_at>=clock_timestamp();
    IF NOT FOUND THEN
        RAISE EXCEPTION 'independent authorization required' USING ERRCODE='42501';
    END IF;
    RETURN result;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.require_approval() FROM PUBLIC;

-- Check even empty statements, before nested triggers can make a decision.
-- Owner maintenance and the fixed denial-only API routine have separate ACLs.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.guard_iam_write() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    scope text;
BEGIN
    IF session_user NOT IN ('atlas_iam','atlas_iam_worker') THEN RETURN NULL; END IF;
    IF current_setting('session_replication_role')<>'origin' THEN
        RAISE EXCEPTION 'IAM writes require normal trigger processing' USING ERRCODE='42501';
    END IF;
    scope:=atlas_auth.require_approval()->>'Scope';
    IF NOT (scope=ANY(TG_ARGV)) THEN
        RAISE EXCEPTION 'invalid authorization scope' USING ERRCODE='42501';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.guard_iam_write() FROM PUBLIC;

CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.users
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('lifecycle','policy');
ALTER TABLE atlas_auth.users ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.external_identities
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('lifecycle');
ALTER TABLE atlas_auth.external_identities ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.roles
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('policy');
ALTER TABLE atlas_auth.roles ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.role_permissions
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('policy');
ALTER TABLE atlas_auth.role_permissions ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.user_roles
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('policy','lifecycle');
ALTER TABLE atlas_auth.user_roles ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.policy_receipts
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('policy');
ALTER TABLE atlas_auth.policy_receipts ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.lifecycle_receipts
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('lifecycle','provider');
ALTER TABLE atlas_auth.lifecycle_receipts ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.enrollments
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('lifecycle','provider','policy');
ALTER TABLE atlas_auth.enrollments ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.external_effects
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('lifecycle','provider','execute');
ALTER TABLE atlas_auth.external_effects ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.provider_retries
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('lifecycle','provider','policy');
ALTER TABLE atlas_auth.provider_retries ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.database_operations
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('manager','credential','execute','lifecycle');
ALTER TABLE atlas_auth.database_operations ENABLE ALWAYS TRIGGER guard_iam;
CREATE TRIGGER guard_iam BEFORE INSERT ON audit.iam_events
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.guard_iam_write('policy','lifecycle','manager','credential','execute','provider','audit');
ALTER TABLE audit.iam_events ENABLE ALWAYS TRIGGER guard_iam;

-- The seal excludes processing state, which must change on retries.
-- No backfill: an existing ledger row alone proves no authorization.
CREATE TABLE atlas_auth.database_authorizations (
    operation_id uuid PRIMARY KEY REFERENCES atlas_auth.database_operations,
    source text NOT NULL CHECK (source IN ('manager','credential','offboarding','containment','reconciliation','operator')),
    cause uuid,
    binding jsonb NOT NULL
);
REVOKE ALL ON atlas_auth.database_authorizations,atlas_auth.transaction_approvals FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.operation_binding(d atlas_auth.database_operations) RETURNS jsonb
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
    SELECT jsonb_build_array(d.operation_id,d.user_id,d.generation,d.actor_id,d.actor_link,
        encode(d.key_hash,'hex'),encode(d.request_hash,'hex'),d.action,d.urgent,d.desired,d.desired_group,
        extract(epoch FROM d.requested_at),extract(epoch FROM d.setup_until))
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.operation_binding(atlas_auth.database_operations) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.authorized_operation(id uuid) RETURNS boolean
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM atlas_auth.database_operations d
        JOIN atlas_auth.database_authorizations a USING(operation_id)
        WHERE d.operation_id=id AND a.binding=atlas_auth.operation_binding(d)) THEN
        RAISE EXCEPTION 'operation lacks independent authorization' USING ERRCODE='42501';
    END IF;
    RETURN true;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.authorized_operation(uuid) FROM PUBLIC;

-- Pass the exact pending effect through the nested trigger, including in
-- subtransactions. The function SET clause restores the caller's value.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION atlas_auth.enqueue_suspension() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET atlas.offboarding_effect='' AS $$
BEGIN
    PERFORM set_config('atlas.offboarding_effect',NEW.operation_id::text,true);
    PERFORM atlas_auth.suspend_database(NEW.user_id,NEW.operation_id);
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.seal_operation() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    decision jsonb;
    origin text;
    parent uuid;
    prior atlas_auth.database_operations;
BEGIN
    IF session_user=current_user THEN
        -- Owner imports (including actorless rows) are not approvals.
        -- Only a nested lifecycle trigger or an explicit restore hold can
        -- authorize an owner-created suspension.
        IF NEW.actor_id IS NOT NULL THEN RETURN NEW; END IF;
        IF pg_trigger_depth()>1 THEN
            SELECT operation_id INTO parent FROM atlas_auth.external_effects
                WHERE user_id=NEW.user_id AND kind='database_suspension' AND state='pending'
                  AND operation_id=nullif(current_setting('atlas.offboarding_effect',true),'')::uuid;
            IF NOT FOUND THEN RETURN NEW; END IF;
            origin:='offboarding';
        ELSE
            parent:=nullif(current_setting('atlas.recovery_operation',true),'')::uuid;
            IF parent IS NULL OR NOT EXISTS (SELECT FROM atlas_auth.database_operations
                WHERE operation_id=parent AND user_id=NEW.user_id AND generation=NEW.generation-1)
                THEN RETURN NEW; END IF;
            origin:='operator';
        END IF;
    ELSE
        decision:=atlas_auth.require_approval();
        IF NEW.actor_id IS NOT NULL THEN
            origin:=decision->>'Scope';
            IF origin IS DISTINCT FROM (CASE WHEN NEW.action IN ('setup','rotate') THEN 'credential' ELSE 'manager' END)
               OR (decision->>'Actor')::bigint IS DISTINCT FROM NEW.actor_id
               OR (decision->>'Employee')::bigint IS DISTINCT FROM NEW.user_id
               OR decision->>'Action' IS DISTINCT FROM NEW.action
               OR (decision->>'Generation')::bigint IS DISTINCT FROM NEW.generation
               OR decision->>'Group' IS DISTINCT FROM NEW.desired_group
               OR (decision->>'Link')::bigint IS DISTINCT FROM NEW.actor_link THEN
                RAISE EXCEPTION 'command differs from approval' USING ERRCODE='42501';
            END IF;
        ELSIF decision->>'Scope'='lifecycle' AND decision->>'Action'='deactivate'
            AND (decision->>'Employee')::bigint=NEW.user_id THEN
            parent:=nullif(current_setting('atlas.iam_correlation',true),'')::uuid;
            IF parent::text=decision->>'Operation' AND EXISTS (SELECT FROM atlas_auth.external_effects WHERE user_id=NEW.user_id
                AND operation_id=parent AND kind='database_suspension' AND state='pending') THEN
                origin:='offboarding';
            END IF;
        ELSIF decision->>'Scope'='execute' AND (decision->>'Employee')::bigint=NEW.user_id THEN
            SELECT * INTO prior FROM atlas_auth.database_operations
                WHERE user_id=NEW.user_id AND generation<NEW.generation ORDER BY generation DESC LIMIT 1;
            parent:=prior.operation_id;
            IF parent::text=decision->>'Operation' AND atlas_auth.authorized_operation(parent) THEN
                IF prior.state='uncertain' OR prior.drift THEN
                    origin:='containment';
                ELSIF prior.desired='disabled' AND prior.urgent AND prior.state IN ('pending','failed')
                    AND NEW.generation>prior.generation THEN
                    origin:='reconciliation';
                END IF;
            END IF;
        END IF;
    END IF;
    IF origin IS NULL OR (NEW.actor_id IS NULL AND (NEW.action<>'disable' OR NOT NEW.urgent)) THEN
        RAISE EXCEPTION 'independent decision missing' USING ERRCODE='42501';
    END IF;
    INSERT INTO atlas_auth.database_authorizations(operation_id,source,cause,binding)
        VALUES(NEW.operation_id,origin,parent,atlas_auth.operation_binding(NEW));
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.seal_operation() FROM PUBLIC;
CREATE TRIGGER seal_operation AFTER INSERT ON atlas_auth.database_operations
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.seal_operation();

-- Owner-only recovery. Bind to the reviewed current row under both locks.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.hold_restored(employee bigint, intent uuid) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    PERFORM pg_advisory_xact_lock_shared(28004);
    PERFORM pg_advisory_xact_lock(28006,hashint8(employee));
    IF NOT EXISTS (SELECT FROM atlas_auth.database_operations
        WHERE user_id=employee AND operation_id=intent AND current_intent) THEN
        RAISE EXCEPTION 'stale hold';
    END IF;
    PERFORM set_config('atlas.recovery_operation',intent::text,true);
    PERFORM atlas_auth.suspend_database(employee,intent);
    PERFORM set_config('atlas.recovery_operation','',true);
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.hold_restored(bigint,uuid) FROM PUBLIC;

-- Deployment preflight also covers grants inherited from PUBLIC and
-- column grants that a table-level privilege test would miss.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.check_iam_login(principal name) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles r WHERE rolname=principal AND
        (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls
        OR EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid OR roleid=r.oid)
        OR EXISTS (SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass
            AND refobjid=r.oid AND deptype='o')))
        OR has_parameter_privilege(principal,'session_replication_role','SET')
        OR has_parameter_privilege(principal,'session_replication_role','ALTER SYSTEM')
        OR has_database_privilege(principal,current_database(),'CREATE')
        OR has_schema_privilege(principal,'atlas_auth','CREATE')
        OR has_schema_privilege(principal,'audit','CREATE')
        OR has_function_privilege(principal,'atlas_auth.hold_restored(bigint,uuid)','EXECUTE')
        OR (principal<>'atlas_iam_worker' AND (
            has_function_privilege(principal,'atlas_auth.suspend_database(bigint,uuid)','EXECUTE')
            OR has_function_privilege(principal,'atlas_auth.reconcile_suspension(uuid,bigint)','EXECUTE')))
        OR EXISTS (SELECT FROM pg_class c WHERE c.relnamespace IN ('atlas_auth'::regnamespace,'audit'::regnamespace)
            AND c.relkind IN ('r','v','p') AND (
                has_table_privilege(principal,c.oid,'TRIGGER,TRUNCATE')
                OR ((principal IN ('atlas_iam_authority','atlas_iam_worker_authority') OR c.relname IN ('transaction_approvals','database_authorizations'))
                AND (has_any_column_privilege(principal,c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
                    OR has_table_privilege(principal,c.oid,'DELETE')))))
        OR (principal NOT IN ('atlas_iam_authority','atlas_iam_worker_authority') AND has_function_privilege(principal,
            'atlas_auth.approve_transaction(text,integer,bytea,jsonb)','EXECUTE')) THEN
        RAISE EXCEPTION 'unsafe IAM role: %',principal USING ERRCODE='42501';
    END IF;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.check_iam_login(name) FROM PUBLIC;

-- Ordinary authorization may record a refusal even if the IAM approval
-- service is down. No supplied outcome, success payload or service identity.
-- +goose StatementBegin
CREATE FUNCTION audit.deny_policy(employee bigint, provider text, external_id text,
    role_id bigint, affected bigint, command text, reason text) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    INSERT INTO audit.iam_events(actor_id,actor_kind,target_type,target_id,action,outcome,reason_code,safe_changes)
    SELECT actor,CASE WHEN actor IS NULL THEN 'unauthenticated' ELSE 'employee' END,
        'role',coalesce(role_id,0)::text,
        CASE WHEN command IN ('create_role','edit_role','retire_role','assign_role','revoke_role')
             THEN command ELSE 'policy_change' END,'denied',
        CASE WHEN reason IN ('invalid_session','invalid_request','conflict') THEN reason ELSE 'policy_denied' END,
        jsonb_build_object('user_id',nullif(affected,0),'before',null,'after',null)
    FROM (SELECT (SELECT i.user_id FROM atlas_auth.external_identities i
        WHERE i.user_id=employee AND i.issuer=provider AND i.subject=external_id) AS actor) AS binding;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION audit.deny_policy(bigint,text,text,bigint,bigint,text,text) FROM PUBLIC;
