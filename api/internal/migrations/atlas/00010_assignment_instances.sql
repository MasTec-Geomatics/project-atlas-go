-- +goose Up
-- Backfill existing grants without altering role versions or replay receipts.
ALTER TABLE atlas_auth.user_roles
    ADD COLUMN assignment_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;

-- Even a direct writer supplying an old ID or moving an assignment must
-- invalidate a previously reviewed revoke.
-- +goose StatementBegin
CREATE FUNCTION atlas_auth.issue_assignment_id() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    NEW.assignment_id := gen_random_uuid();
    RETURN NEW;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION atlas_auth.issue_assignment_id() FROM PUBLIC;
CREATE TRIGGER issue_assignment_id BEFORE INSERT OR UPDATE ON atlas_auth.user_roles
    FOR EACH ROW EXECUTE FUNCTION atlas_auth.issue_assignment_id();
