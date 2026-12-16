-- +goose Up
-- Only reviewed provisioning can link an employee. The existing role rows are
-- neither identity evidence nor a source of automatic enrollment.
CREATE TABLE atlas_auth.users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (btrim(name) <> ''),
    email text NOT NULL CHECK (btrim(email) <> ''),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'active', 'inactive')),
    authentication_cutoff timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE atlas_auth.external_identities (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES atlas_auth.users ON DELETE RESTRICT,
    issuer text COLLATE "C" NOT NULL CHECK (btrim(issuer) <> ''),
    subject text COLLATE "C" NOT NULL CHECK (btrim(subject) <> ''),
    linked_at timestamptz NOT NULL DEFAULT now(),
    retired_at timestamptz CHECK (retired_at >= linked_at),
    UNIQUE (issuer, subject)
);
CREATE INDEX external_identities_user ON atlas_auth.external_identities (user_id);

CREATE TABLE atlas_auth.bootstrap (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    user_id bigint NOT NULL REFERENCES atlas_auth.users ON DELETE RESTRICT,
    sealed_at timestamptz NOT NULL DEFAULT now()
);

CREATE SCHEMA audit;
REVOKE ALL ON SCHEMA audit FROM PUBLIC;

CREATE TABLE audit.iam_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    actor_id bigint REFERENCES atlas_auth.users ON DELETE RESTRICT,
    actor_kind text NOT NULL,
    service_principal text CHECK (btrim(service_principal) <> ''),
    target_type text NOT NULL CHECK (btrim(target_type) <> ''),
    target_id text NOT NULL CHECK (btrim(target_id) <> ''),
    action text NOT NULL CHECK (btrim(action) <> ''),
    outcome text NOT NULL CHECK (btrim(outcome) <> ''),
    reason_code text,
    correlation_id uuid NOT NULL DEFAULT gen_random_uuid(),
    safe_changes jsonb CHECK (jsonb_typeof(safe_changes) = 'object'),
    CHECK (
        (actor_kind = 'employee' AND actor_id IS NOT NULL AND service_principal IS NULL) OR
        (actor_kind = 'service' AND actor_id IS NULL AND service_principal IS NOT NULL) OR
        (actor_kind = 'unauthenticated' AND actor_id IS NULL AND service_principal IS NULL)
    )
);
CREATE INDEX iam_events_actor ON audit.iam_events (actor_id);

-- Retired pairs, employee IDs, audit evidence and the bootstrap seal must
-- survive revocation. Even roles allowed to write cannot reopen enrollment.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.reject_history_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'identity history is permanent' USING ERRCODE = '23514';
END
$$;
-- +goose StatementEnd

CREATE TRIGGER retain_users BEFORE DELETE OR TRUNCATE ON atlas_auth.users
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_user_id BEFORE UPDATE OF id ON atlas_auth.users
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_links BEFORE DELETE OR TRUNCATE ON atlas_auth.external_identities
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_binding BEFORE UPDATE ON atlas_auth.external_identities
    FOR EACH ROW WHEN (OLD.retired_at IS NOT NULL OR NEW.retired_at IS NULL OR
        (OLD.id, OLD.user_id, OLD.issuer, OLD.subject, OLD.linked_at) IS DISTINCT FROM
        (NEW.id, NEW.user_id, NEW.issuer, NEW.subject, NEW.linked_at))
    EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_bootstrap BEFORE UPDATE OR DELETE OR TRUNCATE ON atlas_auth.bootstrap
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_iam_events BEFORE UPDATE OR DELETE OR TRUNCATE ON audit.iam_events
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

-- Capture the database login separately from application-level decisions.
-- A direct writer does not need INSERT or SELECT on the audit sink. Never
-- copy contact fields, subject strings, grantor text or arbitrary row JSON.
-- +goose StatementBegin
CREATE FUNCTION audit.identity_change() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    target text;
    prior jsonb;
    following jsonb;
BEGIN
    CASE TG_TABLE_NAME
    WHEN 'users' THEN
        target := NEW.id::text;
        IF TG_OP = 'UPDATE' THEN
            prior := jsonb_build_object('status', OLD.status, 'cutoff', OLD.authentication_cutoff);
        END IF;
        following := jsonb_build_object('status', NEW.status, 'cutoff', NEW.authentication_cutoff);
    WHEN 'external_identities' THEN
        target := NEW.id::text;
        IF TG_OP = 'UPDATE' THEN
            prior := jsonb_build_object('user_id', OLD.user_id, 'retired_at', OLD.retired_at);
        END IF;
        following := jsonb_build_object('user_id', NEW.user_id, 'retired_at', NEW.retired_at);
    WHEN 'reference_roles' THEN
        IF TG_OP <> 'INSERT' THEN
            prior := jsonb_build_object('role', OLD.role, 'pair',
                encode(sha256(convert_to(jsonb_build_array(OLD.issuer, OLD.subject)::text, 'UTF8')), 'hex'));
        END IF;
        IF TG_OP <> 'DELETE' THEN
            following := jsonb_build_object('role', NEW.role, 'pair',
                encode(sha256(convert_to(jsonb_build_array(NEW.issuer, NEW.subject)::text, 'UTF8')), 'hex'));
        END IF;
        target := coalesce(following, prior)->>'pair';
    WHEN 'bootstrap' THEN
        target := NEW.user_id::text;
        following := jsonb_build_object('sealed_at', NEW.sealed_at);
    END CASE;
    INSERT INTO audit.iam_events (
        actor_kind, service_principal, target_type, target_id, action, outcome, safe_changes
    ) VALUES (
        'service', session_user, TG_TABLE_NAME, target, TG_TABLE_NAME || '.' || lower(TG_OP),
        'success', jsonb_build_object('before', prior, 'after', following)
    );
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION audit.identity_change() FROM PUBLIC;

CREATE TRIGGER audit_users AFTER INSERT OR UPDATE ON atlas_auth.users
    FOR EACH ROW EXECUTE FUNCTION audit.identity_change();
CREATE TRIGGER audit_links AFTER INSERT OR UPDATE ON atlas_auth.external_identities
    FOR EACH ROW EXECUTE FUNCTION audit.identity_change();
CREATE TRIGGER audit_reference_roles AFTER INSERT OR UPDATE OR DELETE ON atlas_auth.reference_roles
    FOR EACH ROW EXECUTE FUNCTION audit.identity_change();
CREATE TRIGGER audit_seal AFTER INSERT ON atlas_auth.bootstrap
    FOR EACH ROW EXECUTE FUNCTION audit.identity_change();
