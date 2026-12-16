-- +goose Up
-- Preserve eligibility before host provisioning changes links or employee
-- status. Legacy grants remain separate and freeze at activation.
CREATE TABLE atlas_auth.phase3_links (
    identity_id bigint PRIMARY KEY REFERENCES atlas_auth.external_identities
);
INSERT INTO atlas_auth.phase3_links (identity_id)
SELECT i.id FROM atlas_auth.external_identities i
JOIN atlas_auth.users u ON u.id = i.user_id
WHERE i.retired_at IS NULL AND u.status = 'active'
  AND (u.authentication_cutoff IS NULL OR
       (isfinite(u.authentication_cutoff) AND u.authentication_cutoff <= statement_timestamp()));
CREATE TRIGGER retain_phase3_links BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE
    ON atlas_auth.phase3_links FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
