-- +goose Up
-- No identity or legacy grant implies an assignment. The operator explicitly
-- activates the reviewed graph after bootstrap or staged comparison.
CREATE TABLE atlas_auth.permissions (
    name text COLLATE "C" PRIMARY KEY CHECK (name ~ '^[a-z][a-z0-9_]{0,99}$'),
    administrative boolean NOT NULL DEFAULT false
);
CREATE TABLE atlas_auth.roles (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL UNIQUE CHECK (btrim(name) <> ''),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    version_tx xid8 NOT NULL DEFAULT pg_current_xact_id(),
    retired_at timestamptz
);
CREATE TABLE atlas_auth.role_permissions (
    role_id bigint NOT NULL REFERENCES atlas_auth.roles,
    permission text NOT NULL REFERENCES atlas_auth.permissions,
    PRIMARY KEY (role_id, permission)
);
CREATE TABLE atlas_auth.user_roles (
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    role_id bigint NOT NULL REFERENCES atlas_auth.roles,
    PRIMARY KEY (user_id, role_id)
);
CREATE INDEX user_roles_role ON atlas_auth.user_roles (role_id);
CREATE TABLE atlas_auth.policy_activation (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton)
);

-- Once another employee has held full authority the initial recovery
-- command stays closed, even if that authority came from custom roles.
CREATE TABLE atlas_auth.recovery_seal (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton)
);
CREATE TRIGGER retain_recovery_seal BEFORE UPDATE OR DELETE OR TRUNCATE ON atlas_auth.recovery_seal
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

INSERT INTO atlas_auth.permissions (name, administrative) VALUES
    ('use_application', false), ('view_profile', false),
    ('view_reference', false), ('submit_loads', false), ('cancel_loads', false),
    ('retry_loads', false), ('inspect_sources', false), ('check_sources', false),
    ('import_sources', false), ('edit_sources', false), ('rollback_sources', false),
    ('schedule_loads', false), ('publish_reference', false),
    ('manage_registry', true), ('manage_employees', true), ('manage_identities', true),
    ('manage_roles', true), ('manage_assignments', true), ('manage_database', true),
    ('review_audit', true);

INSERT INTO atlas_auth.roles (name) VALUES ('Standard user'), ('Maintainer'), ('Admin');
-- Materialize only the initial grants. Future permissions start unassigned.
INSERT INTO atlas_auth.role_permissions (role_id, permission)
SELECT 1, name FROM atlas_auth.permissions WHERE name IN ('use_application', 'view_profile')
UNION ALL SELECT 2, name FROM atlas_auth.permissions WHERE NOT administrative
UNION ALL SELECT 3, name FROM atlas_auth.permissions;

CREATE VIEW atlas_auth.effective_permissions AS
    SELECT DISTINCT ur.user_id, rp.permission
    FROM atlas_auth.user_roles ur
    JOIN atlas_auth.users u ON u.id = ur.user_id
    JOIN atlas_auth.roles r ON r.id = ur.role_id
    JOIN atlas_auth.role_permissions rp ON rp.role_id = r.id
    WHERE u.status = 'active' AND r.retired_at IS NULL;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.full_admin(employee bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT EXISTS (
        SELECT FROM atlas_auth.users u
        JOIN atlas_auth.external_identities i ON i.user_id = u.id
        WHERE u.id = employee AND u.status = 'active' AND i.retired_at IS NULL
    ) AND NOT EXISTS (
        SELECT name FROM atlas_auth.permissions WHERE administrative
        EXCEPT
        SELECT permission FROM atlas_auth.effective_permissions WHERE user_id = employee
    )
$$;
-- +goose StatementEnd

-- A policy edit may rename a role and replace many edges. Give it one
-- revision per transaction, including writes made outside the service.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.version_role() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    NEW.version_tx := pg_current_xact_id();
    IF TG_OP = 'INSERT' THEN
        NEW.version := 1;
    ELSE
        NEW.version := OLD.version + (OLD.version_tx <> NEW.version_tx)::int;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.version_role() FROM PUBLIC;
CREATE TRIGGER version_role BEFORE INSERT OR UPDATE ON atlas_auth.roles
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.version_role();

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.version_permission_change() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    UPDATE atlas_auth.roles SET version_tx = pg_current_xact_id()
    WHERE id IN (OLD.role_id, NEW.role_id) AND version_tx <> pg_current_xact_id();
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.version_permission_change() FROM PUBLIC;
CREATE TRIGGER version_permission_change AFTER INSERT OR DELETE OR UPDATE ON atlas_auth.role_permissions
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.version_permission_change();

-- Direct changes use the same lock as application and host transactions.
-- A snapshot fixed before a lock wait cannot safely check the resulting graph.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.lock_policy() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'policy changes require read committed' USING ERRCODE = '25000';
    END IF;
    PERFORM pg_advisory_xact_lock(28004);
    IF TG_TABLE_NAME = 'reference_roles' AND EXISTS (TABLE atlas_auth.policy_activation) THEN
        RAISE EXCEPTION 'legacy assignments are frozen' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.lock_policy() FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.check_policy() RETURNS trigger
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
    IF EXISTS (TABLE atlas_auth.policy_activation)
       AND NOT EXISTS (TABLE atlas_auth.recovery_seal)
       AND EXISTS (SELECT FROM atlas_auth.users u JOIN atlas_auth.bootstrap b ON u.id <> b.user_id
                   WHERE atlas_auth.full_admin(u.id)) THEN
        INSERT INTO atlas_auth.recovery_seal DEFAULT VALUES;
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.check_policy() FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.check_status() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF OLD.authentication_cutoff IS NOT NULL AND
        (NEW.authentication_cutoff IS NULL OR NEW.authentication_cutoff < OLD.authentication_cutoff) THEN
        RAISE EXCEPTION 'session cutoff cannot recede' USING ERRCODE = '23514';
    END IF;
    IF OLD.status = 'active' AND NEW.status <> 'active' THEN
        NEW.authentication_cutoff := greatest(NEW.authentication_cutoff, clock_timestamp());
        DELETE FROM atlas_auth.user_roles WHERE user_id = OLD.id;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.check_status() FROM PUBLIC;
CREATE TRIGGER enforce_status BEFORE UPDATE ON atlas_auth.users
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.check_status();

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.expire_link_sessions() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    UPDATE atlas_auth.users SET authentication_cutoff = greatest(authentication_cutoff, clock_timestamp()),
        updated_at = clock_timestamp() WHERE id = OLD.user_id;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.expire_link_sessions() FROM PUBLIC;
CREATE TRIGGER expire_link_sessions AFTER UPDATE ON atlas_auth.external_identities
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.expire_link_sessions();

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.check_assignment() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM atlas_auth.users WHERE id = NEW.user_id AND status = 'active')
       OR NOT EXISTS (SELECT FROM atlas_auth.roles WHERE id = NEW.role_id AND retired_at IS NULL) THEN
        RAISE EXCEPTION 'assignment requires an active employee and role' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.check_assignment() FROM PUBLIC;
CREATE TRIGGER enforce_assignment BEFORE INSERT OR UPDATE ON atlas_auth.user_roles
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.check_assignment();

-- Project only identifiers and registered permissions. Role labels are
-- operator input, so use a digest to identify a rename without copying text.
-- +goose StatementBegin
CREATE FUNCTION audit.policy_change() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    target text;
    prior jsonb;
    following jsonb;
BEGIN
    CASE TG_TABLE_NAME
    WHEN 'roles' THEN
        target := NEW.id::text;
        IF TG_OP = 'UPDATE' THEN
            prior := jsonb_build_object('version', OLD.version, 'retired_at', OLD.retired_at,
                'label_digest', encode(sha256(convert_to(OLD.name, 'UTF8')), 'hex'));
        END IF;
        following := jsonb_build_object('version', NEW.version, 'retired_at', NEW.retired_at,
            'label_digest', encode(sha256(convert_to(NEW.name, 'UTF8')), 'hex'));
    WHEN 'user_roles' THEN
        target := coalesce(NEW.user_id, OLD.user_id)::text;
        IF TG_OP <> 'INSERT' THEN
            prior := jsonb_build_object('user_id', OLD.user_id, 'role_id', OLD.role_id);
        END IF;
        IF TG_OP <> 'DELETE' THEN
            following := jsonb_build_object('user_id', NEW.user_id, 'role_id', NEW.role_id);
        END IF;
    WHEN 'role_permissions' THEN
        target := coalesce(NEW.role_id, OLD.role_id)::text;
        IF TG_OP <> 'INSERT' THEN
            prior := jsonb_build_object('role_id', OLD.role_id, 'permission', OLD.permission);
        END IF;
        IF TG_OP <> 'DELETE' THEN
            following := jsonb_build_object('role_id', NEW.role_id, 'permission', NEW.permission);
        END IF;
    WHEN 'permissions' THEN
        target := NEW.name;
        following := jsonb_build_object('administrative', NEW.administrative);
    WHEN 'policy_activation' THEN
        target := 'policy';
        following := jsonb_build_object('activated', true);
    END CASE;
    INSERT INTO audit.iam_events (
        actor_kind, service_principal, target_type, target_id, action, outcome, reason_code, safe_changes
    ) VALUES (
        'service', session_user, TG_TABLE_NAME, target, TG_TABLE_NAME || '.' || lower(TG_OP),
        'success', 'database_change', jsonb_build_object('before', prior, 'after', following)
    );
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION audit.policy_change() FROM PUBLIC;

CREATE TRIGGER retain_activation BEFORE UPDATE OR DELETE ON atlas_auth.policy_activation
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_permissions BEFORE UPDATE OR DELETE ON atlas_auth.permissions
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_roles BEFORE UPDATE OF id OR DELETE ON atlas_auth.roles
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
CREATE TRIGGER retain_retirement BEFORE UPDATE ON atlas_auth.roles
    FOR EACH ROW WHEN (OLD.retired_at IS NOT NULL) EXECUTE FUNCTION atlas_auth.reject_history_change();

-- +goose StatementBegin
DO $$
DECLARE
    rel text;
BEGIN
    FOREACH rel IN ARRAY ARRAY['permissions', 'roles', 'role_permissions', 'user_roles', 'policy_activation'] LOOP
        EXECUTE format('CREATE TRIGGER retain_policy BEFORE TRUNCATE ON atlas_auth.%I
            FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change()', rel);
        EXECUTE format('CREATE TRIGGER audit_policy AFTER INSERT OR UPDATE OR DELETE ON atlas_auth.%I
            FOR EACH ROW EXECUTE FUNCTION audit.policy_change()', rel);
    END LOOP;
    FOREACH rel IN ARRAY ARRAY['permissions', 'roles', 'role_permissions', 'user_roles', 'policy_activation',
                                'users', 'external_identities', 'bootstrap', 'reference_roles'] LOOP
        EXECUTE format('CREATE TRIGGER lock_policy BEFORE INSERT OR UPDATE OR DELETE ON atlas_auth.%I
            FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.lock_policy()', rel);
        EXECUTE format('CREATE CONSTRAINT TRIGGER retain_full_admin AFTER INSERT OR UPDATE OR DELETE ON atlas_auth.%I
            DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION atlas_auth.check_policy()', rel);
    END LOOP;
END
$$;
-- +goose StatementEnd
