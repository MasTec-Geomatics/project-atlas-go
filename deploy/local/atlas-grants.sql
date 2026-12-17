-- Run as the Atlas owner after migrations with separate non-owner logins.
GRANT CONNECT ON DATABASE atlas TO atlas_api, atlas_iam;
GRANT USAGE ON SCHEMA atlas_auth, audit TO atlas_api, atlas_iam;
GRANT SELECT ON atlas_auth.effective_permissions, atlas_auth.policy_activation TO atlas_api, atlas_iam;

-- Ordinary requests can resolve access and record only permission denials.
GRANT SELECT (id, status, authentication_cutoff) ON atlas_auth.users TO atlas_api;
GRANT SELECT (user_id, issuer, subject, retired_at) ON atlas_auth.external_identities TO atlas_api;
GRANT EXECUTE ON FUNCTION audit.deny_policy(bigint,text,text,bigint,bigint,text,text) TO atlas_api;
GRANT EXECUTE ON FUNCTION audit.deny_permission(bigint, text, text) TO atlas_api;

-- IAM owns neither the tables nor the audit history. Only the filtered
-- provider view permits an external effect to be marked complete.
GRANT SELECT, INSERT (name, email), UPDATE (name, email, status, updated_at) ON atlas_auth.users TO atlas_iam;
GRANT SELECT, INSERT (user_id, issuer, subject), UPDATE (retired_at) ON atlas_auth.external_identities TO atlas_iam;
GRANT SELECT ON atlas_auth.permissions, atlas_auth.external_effects TO atlas_iam;
GRANT EXECUTE ON FUNCTION atlas_auth.full_admin(bigint) TO atlas_iam;
GRANT SELECT, INSERT (name), UPDATE (name, retired_at) ON atlas_auth.roles TO atlas_iam;
GRANT SELECT, INSERT, DELETE ON atlas_auth.role_permissions TO atlas_iam;
GRANT SELECT, INSERT (user_id, role_id), DELETE ON atlas_auth.user_roles TO atlas_iam;
GRANT SELECT, INSERT ON atlas_auth.policy_receipts TO atlas_iam;
GRANT SELECT, INSERT, UPDATE (state) ON atlas_auth.lifecycle_receipts TO atlas_iam;
GRANT SELECT, INSERT, UPDATE (state, subject, expires_at) ON atlas_auth.enrollments TO atlas_iam;
GRANT SELECT, UPDATE (state) ON atlas_auth.provider_revocations TO atlas_iam;
GRANT INSERT, SELECT (id, occurred_at, actor_id, actor_kind, target_type, target_id,
    action, outcome, reason_code, correlation_id) ON audit.iam_events TO atlas_iam;

-- GRANT is additive. Refuse a reused ordinary login with prior IAM writes,
-- including a column-level grant that a table-only check would miss.
DO $$
BEGIN
    IF EXISTS (
        SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE n.nspname IN ('atlas_auth', 'audit') AND c.relkind IN ('r','p','v')
        AND (has_any_column_privilege('atlas_api', c.oid, 'INSERT,UPDATE')
             OR has_table_privilege('atlas_api', c.oid, 'DELETE,TRUNCATE'))
    ) THEN
        RAISE EXCEPTION 'ordinary API login has IAM write privileges' USING ERRCODE='42501';
    END IF;
    IF has_any_column_privilege('atlas_api', 'audit.iam_events', 'SELECT')
       OR has_column_privilege('atlas_api', 'atlas_auth.users', 'email', 'SELECT')
       OR has_column_privilege('atlas_api', 'atlas_auth.users', 'name', 'SELECT') THEN
        RAISE EXCEPTION 'ordinary API login has private IAM read privileges' USING ERRCODE='42501';
    END IF;
    IF has_any_column_privilege('atlas_iam', 'atlas_auth.external_effects', 'INSERT,UPDATE')
       OR has_any_column_privilege('atlas_iam', 'audit.iam_events', 'UPDATE')
       OR has_column_privilege('atlas_iam', 'audit.iam_events', 'safe_changes', 'SELECT')
       OR has_table_privilege('atlas_iam', 'audit.iam_events', 'DELETE,TRUNCATE')
       OR has_table_privilege('atlas_iam', 'atlas_auth.external_effects', 'DELETE,TRUNCATE') THEN
        RAISE EXCEPTION 'IAM login has excess audit or effect privileges' USING ERRCODE='42501';
    END IF;
END
$$;

-- The independent connection may attest a transaction but has no IAM data access.
GRANT CONNECT ON DATABASE atlas TO atlas_iam_authority;
GRANT USAGE ON SCHEMA atlas_auth TO atlas_iam_authority;
GRANT EXECUTE ON FUNCTION atlas_auth.approve_transaction(text,integer,bytea,jsonb) TO atlas_iam_authority;

SELECT atlas_auth.check_iam_login('atlas_api');
SELECT atlas_auth.check_iam_login('atlas_iam');
SELECT atlas_auth.check_iam_login('atlas_iam_authority');
