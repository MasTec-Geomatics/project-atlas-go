-- +goose Up
-- Statement-level truncation would bypass the row-level grant audit.
CREATE TRIGGER retain_reference_grant_history BEFORE TRUNCATE ON atlas_auth.reference_roles
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();

-- One host transaction can produce several direct-change events and one
-- logical decision. Correlation is for grouping only, never proof of identity.
ALTER TABLE audit.iam_events ALTER COLUMN correlation_id SET DEFAULT
    coalesce(nullif(current_setting('atlas.iam_correlation', true), '')::uuid, gen_random_uuid());
