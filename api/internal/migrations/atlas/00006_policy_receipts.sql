-- +goose Up
-- Committed policy writes can be replayed after a lost response without
-- restoring revoked assignments or exposing request text through the ledger.
CREATE TABLE atlas_auth.policy_receipts (
    actor_id bigint NOT NULL REFERENCES atlas_auth.users,
    key_hash bytea NOT NULL CHECK (octet_length(key_hash) = 32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    role_id bigint NOT NULL REFERENCES atlas_auth.roles,
    version bigint NOT NULL CHECK (version > 0),
    operation_id uuid UNIQUE NOT NULL,
    PRIMARY KEY (actor_id, key_hash)
);
CREATE TRIGGER retain_policy_receipts BEFORE UPDATE OR DELETE OR TRUNCATE ON atlas_auth.policy_receipts
    FOR EACH STATEMENT EXECUTE FUNCTION atlas_auth.reject_history_change();
