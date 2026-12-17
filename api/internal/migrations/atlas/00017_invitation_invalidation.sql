-- +goose Up
-- Match version_employee's invalidation condition. An earlier edit can
-- expire the invitation before the recipient address itself is corrected.
CREATE OR REPLACE TRIGGER capture_superseded_invitation BEFORE UPDATE ON atlas_auth.users
    FOR EACH ROW WHEN (
        (OLD.name, OLD.email, OLD.status, OLD.authentication_cutoff)
        IS DISTINCT FROM (NEW.name, NEW.email, NEW.status, NEW.authentication_cutoff)
    ) EXECUTE FUNCTION atlas_auth.capture_superseded_invitation();
