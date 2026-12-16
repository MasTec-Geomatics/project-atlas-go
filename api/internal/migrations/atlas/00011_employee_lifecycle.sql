-- +goose Up
ALTER TABLE atlas_auth.users ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0);

-- IDs identify requests. No enrollment ID is accepted as authentication.
CREATE TABLE atlas_auth.enrollments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    action text NOT NULL CHECK (action IN ('invite','link','recover','unlink')),
    issuer text COLLATE "C" NOT NULL CHECK (btrim(issuer) <> ''),
    subject text COLLATE "C" NOT NULL CHECK (action='invite' OR btrim(subject) <> ''),
    link_id bigint REFERENCES atlas_auth.external_identities,
    requested_by bigint NOT NULL REFERENCES atlas_auth.users CHECK (requested_by <> user_id),
    independent boolean NOT NULL,
    expires_at timestamptz NOT NULL,
    state text NOT NULL CHECK (state IN ('pending','sent','unsupported','ambiguous','proved','awaiting_approval','expired','confirmed')),
    CHECK ((action IN ('unlink','recover')) = (link_id IS NOT NULL))
);
CREATE UNIQUE INDEX single_invitation ON atlas_auth.enrollments(user_id)
    WHERE action='invite' AND state IN ('pending','sent','ambiguous','proved');
CREATE UNIQUE INDEX reserved_identity ON atlas_auth.enrollments(issuer,subject)
    WHERE subject <> '' AND state IN ('pending','sent','ambiguous','proved');
CREATE INDEX employee_enrollments ON atlas_auth.enrollments(user_id);

-- Independent proof submissions are scoped to their exact provider pair.
-- Administrative changes are scoped to the permanent employee ID.
CREATE TABLE atlas_auth.lifecycle_receipts (
    actor_scope bytea NOT NULL CHECK (octet_length(actor_scope)=32),
    key_hash bytea NOT NULL CHECK (octet_length(key_hash)=32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash)=32),
    operation_id uuid UNIQUE NOT NULL,
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    version bigint NOT NULL CHECK (version>0),
    enrollment_id uuid REFERENCES atlas_auth.enrollments,
    state text NOT NULL,
    PRIMARY KEY (actor_scope,key_hash)
);
CREATE TRIGGER retain_lifecycle_receipts BEFORE DELETE OR TRUNCATE ON atlas_auth.lifecycle_receipts
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

-- Intent is durable even before the database provisioning worker is installed.
CREATE TABLE atlas_auth.external_effects (
    operation_id uuid NOT NULL,
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    kind text NOT NULL CHECK (kind IN ('database_suspension','provider_revocation')),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','confirmed')),
    PRIMARY KEY (operation_id, user_id, kind)
);
CREATE INDEX pending_employee_effects ON atlas_auth.external_effects(user_id) WHERE state='pending';
-- Only this filtered view can be granted to the API for provider completion.
CREATE VIEW atlas_auth.provider_revocations AS
    SELECT operation_id, user_id, state FROM atlas_auth.external_effects
    WHERE kind='provider_revocation' WITH LOCAL CHECK OPTION;

-- Trigger name sorts after enforce_status, which also advances the cutoff.
-- The existing link retirement trigger updates the same employee row.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.version_employee() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    operation uuid;
BEGIN
    NEW.version := OLD.version + 1;
    NEW.updated_at := clock_timestamp();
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
        INSERT INTO atlas_auth.external_effects(operation_id,user_id,kind)
        VALUES (operation,OLD.id,'database_suspension'), (operation,OLD.id,'provider_revocation');
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.version_employee() FROM PUBLIC;
CREATE TRIGGER version_employee BEFORE UPDATE ON atlas_auth.users
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.version_employee();
