-- +goose Up
-- Keep host backfill tied to the original, reviewed templates after a
-- subsequent role edit.
-- Refuse a busy candidate before taking snapshots. Do not wait while
-- holding one lock for a writer that acquired the tables in reverse order.
LOCK TABLE atlas_auth.user_roles, atlas_auth.role_permissions IN SHARE ROW EXCLUSIVE MODE NOWAIT;
CREATE TABLE atlas_auth.seed_permissions (
    role_id bigint NOT NULL REFERENCES atlas_auth.roles,
    permission text NOT NULL REFERENCES atlas_auth.permissions,
    PRIMARY KEY (role_id, permission)
);
INSERT INTO atlas_auth.seed_permissions (role_id, permission)
SELECT role_id, permission FROM atlas_auth.role_permissions WHERE role_id IN (1, 2, 3);
CREATE TRIGGER retain_seed_permissions BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE
    ON atlas_auth.seed_permissions FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

-- A replay after revocation cannot recreate a grant. This receipt includes
-- assignments made outside the host command. Policy administration retains
-- its separate, authorized path for fresh decisions.
CREATE TABLE atlas_auth.seed_assignments (
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    role_id bigint NOT NULL REFERENCES atlas_auth.roles CHECK (role_id IN (1, 2, 3)),
    PRIMARY KEY (user_id, role_id)
);
CREATE TRIGGER retain_seed_assignments BEFORE UPDATE OR DELETE OR TRUNCATE
    ON atlas_auth.seed_assignments FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.record_seed_assignment() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO atlas_auth.seed_assignments (user_id, role_id)
    VALUES (NEW.user_id, NEW.role_id) ON CONFLICT DO NOTHING;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.record_seed_assignment() FROM PUBLIC;
CREATE TRIGGER record_seed_assignment AFTER INSERT OR UPDATE ON atlas_auth.user_roles
    FOR EACH ROW WHEN (NEW.role_id IN (1, 2, 3)) EXECUTE FUNCTION atlas_auth.record_seed_assignment();

-- The trigger lock fences concurrent assignments before the backfill snapshot.
INSERT INTO atlas_auth.seed_assignments (user_id, role_id)
SELECT user_id, role_id FROM atlas_auth.user_roles WHERE role_id IN (1, 2, 3);
