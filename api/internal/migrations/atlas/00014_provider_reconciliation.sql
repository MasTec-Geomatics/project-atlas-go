-- +goose Up
-- Capture the precise revocation targets in the same local transaction as
-- the decision. Neither the provider payload nor the management key is stored.
CREATE TABLE atlas_auth.provider_retries (
    operation_id uuid NOT NULL,
    user_id bigint NOT NULL REFERENCES atlas_auth.users,
    link_ids bigint[],
    enrollment_id uuid REFERENCES atlas_auth.enrollments,
    issuer text,
    recipient text,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    due_at timestamptz DEFAULT now(),
    confirmed boolean NOT NULL DEFAULT false,
    PRIMARY KEY (operation_id,user_id),
    CHECK ((link_ids IS NOT NULL AND enrollment_id IS NULL AND issuer IS NULL AND recipient IS NULL)
        OR (link_ids IS NULL AND enrollment_id IS NOT NULL AND issuer IS NOT NULL AND (confirmed OR recipient IS NOT NULL)))
);
CREATE INDEX provider_retries_due ON atlas_auth.provider_retries(due_at) WHERE due_at IS NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION atlas_auth.capture_revocation() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO atlas_auth.provider_retries(operation_id,user_id,link_ids)
    VALUES (NEW.operation_id,NEW.user_id,ARRAY(
        SELECT id FROM atlas_auth.external_identities WHERE user_id=NEW.user_id AND retired_at IS NULL
    ));
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.capture_revocation() FROM PUBLIC;
CREATE TRIGGER capture_revocation AFTER INSERT ON atlas_auth.external_effects
    FOR EACH ROW WHEN (NEW.kind='provider_revocation') EXECUTE FUNCTION atlas_auth.capture_revocation();

-- Only a known, current deactivation is eligible for automatic recovery.
-- Include retired links in this one-time backfill since retirement may
-- have followed the deactivation. A retired pair cannot be reassigned.
INSERT INTO atlas_auth.provider_retries(operation_id,user_id,link_ids)
SELECT r.operation_id,r.user_id,ARRAY(
    SELECT id FROM atlas_auth.external_identities WHERE user_id=r.user_id
)
FROM atlas_auth.provider_revocations r JOIN atlas_auth.users u ON u.id=r.user_id
WHERE r.state='pending' AND u.status='inactive' AND u.deactivation_id=r.operation_id;

-- Run before version_employee expires the invite. Delivery may still be
-- in flight, so capture the previous address even for a pending receipt.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.capture_superseded_invitation() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO atlas_auth.provider_retries(operation_id,user_id,enrollment_id,issuer,recipient)
    SELECT r.operation_id,OLD.id,e.id,e.issuer,OLD.email
    FROM atlas_auth.enrollments e JOIN atlas_auth.lifecycle_receipts r ON r.enrollment_id=e.id
    WHERE e.user_id=OLD.id AND e.action='invite' AND e.state IN ('pending','sent','ambiguous','proved')
        AND r.user_id=OLD.id AND r.state IN ('pending','sent','ambiguous');
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.capture_superseded_invitation() FROM PUBLIC;
CREATE TRIGGER capture_superseded_invitation BEFORE UPDATE OF email ON atlas_auth.users
    FOR EACH ROW WHEN (NEW.email IS DISTINCT FROM OLD.email) EXECUTE FUNCTION atlas_auth.capture_superseded_invitation();

-- The worker reports just a boolean on an existing due intent. It cannot
-- manufacture targets, choose audit fields or change a database suspension.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.record_provider_attempt() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF OLD.due_at IS NULL OR OLD.due_at>clock_timestamp() THEN
        RAISE EXCEPTION 'provider retry not due';
    END IF;
    IF OLD.enrollment_id IS NULL THEN
        UPDATE atlas_auth.provider_revocations r SET state=CASE WHEN NEW.confirmed THEN 'confirmed' ELSE 'pending' END
        WHERE r.operation_id=OLD.operation_id AND r.user_id=OLD.user_id AND r.state='pending'
            AND EXISTS (SELECT FROM atlas_auth.users u WHERE u.id=r.user_id
                AND u.status='inactive' AND u.deactivation_id=r.operation_id);
        IF NOT FOUND THEN
            RAISE EXCEPTION 'obsolete provider revocation';
        END IF;
    END IF;
    NEW.attempts := OLD.attempts+1;
    NEW.due_at := CASE WHEN NOT NEW.confirmed AND NEW.attempts<5
        THEN clock_timestamp() + interval '1 minute' * (1 << OLD.attempts) END;
    IF NEW.confirmed THEN
        NEW.recipient := NULL;
    END IF;
    INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,outcome,reason_code,correlation_id,safe_changes)
    VALUES ('service','iam_worker','employee',OLD.user_id::text,
        CASE WHEN OLD.enrollment_id IS NULL THEN 'provider_revocation' ELSE 'invitation_revocation' END,
        CASE WHEN NEW.confirmed THEN 'success' WHEN NEW.due_at IS NULL THEN 'failed'
             WHEN OLD.enrollment_id IS NULL THEN 'pending' ELSE 'ambiguous' END,
        CASE WHEN NEW.confirmed THEN 'provider_result' ELSE 'provider_error' END,
        OLD.operation_id,jsonb_build_object('attempt',NEW.attempts,'confirmed',NEW.confirmed));
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.record_provider_attempt() FROM PUBLIC;
CREATE TRIGGER record_provider_attempt BEFORE UPDATE OF confirmed ON atlas_auth.provider_retries
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.record_provider_attempt();
