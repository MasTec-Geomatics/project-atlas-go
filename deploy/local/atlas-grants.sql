-- Run as the Atlas owner after migrations with separate non-owner logins.
GRANT CONNECT ON DATABASE atlas TO atlas_api, atlas_admin;
GRANT USAGE ON SCHEMA atlas_auth, audit TO atlas_api, atlas_admin;
GRANT SELECT ON atlas_auth.effective_permissions, atlas_auth.policy_activation TO atlas_api, atlas_admin;

-- Ordinary requests can resolve access and record only permission denials.
GRANT SELECT (id, status, authentication_cutoff) ON atlas_auth.users TO atlas_api;
GRANT SELECT (user_id, issuer, subject, retired_at) ON atlas_auth.external_identities TO atlas_api;
GRANT EXECUTE ON FUNCTION audit.deny_permission(bigint, text, text) TO atlas_api;

-- Application administration cannot issue database roles or rewrite identity history.
GRANT SELECT, INSERT (name, email, status), UPDATE (status) ON atlas_auth.users TO atlas_admin;
GRANT SELECT, INSERT (user_id, issuer, subject) ON atlas_auth.external_identities TO atlas_admin;
GRANT SELECT ON atlas_auth.permissions TO atlas_admin;
GRANT EXECUTE ON FUNCTION atlas_auth.full_admin(bigint) TO atlas_admin;
GRANT SELECT, INSERT (name), UPDATE (name) ON atlas_auth.roles TO atlas_admin;
GRANT SELECT, INSERT, DELETE ON atlas_auth.role_permissions TO atlas_admin;
GRANT SELECT, INSERT (user_id, role_id), DELETE ON atlas_auth.user_roles TO atlas_admin;
GRANT INSERT ON audit.iam_events TO atlas_admin;

-- GRANT is additive. Catch pre-existing writes, including individual columns.
DO $$
BEGIN
    IF EXISTS (
        SELECT FROM pg_roles WHERE rolname IN ('atlas_api','atlas_admin')
          AND (has_database_privilege(oid,current_database(),'CREATE')
               OR has_schema_privilege(oid,'atlas_auth','CREATE')
               OR has_schema_privilege(oid,'audit','CREATE'))
    ) THEN
        RAISE EXCEPTION 'unexpected schema privileges' USING ERRCODE='42501';
    END IF;
    IF EXISTS (
        SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE n.nspname IN ('atlas_auth', 'audit') AND c.relkind IN ('r','p','v')
        AND (has_any_column_privilege('atlas_api', c.oid, 'INSERT,UPDATE')
             OR has_table_privilege('atlas_api', c.oid, 'DELETE,TRUNCATE,TRIGGER'))
    ) THEN
        RAISE EXCEPTION 'ordinary API login has write privileges' USING ERRCODE='42501';
    END IF;
    IF has_any_column_privilege('atlas_api', 'audit.iam_events', 'SELECT')
       OR has_column_privilege('atlas_api', 'atlas_auth.users', 'email', 'SELECT')
       OR has_column_privilege('atlas_api', 'atlas_auth.users', 'name', 'SELECT') THEN
        RAISE EXCEPTION 'ordinary API login has private read privileges' USING ERRCODE='42501';
    END IF;
    IF has_any_column_privilege('atlas_admin', 'audit.iam_events', 'SELECT') OR EXISTS (
        SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
        WHERE n.nspname IN ('atlas_auth', 'audit') AND c.relkind IN ('r','p','v')
        AND (has_table_privilege('atlas_admin', c.oid, 'TRUNCATE,TRIGGER')
             OR (has_table_privilege('atlas_admin', c.oid, 'DELETE')
                 AND c.relname NOT IN ('role_permissions','user_roles'))
             OR (has_column_privilege('atlas_admin', c.oid, a.attnum, 'UPDATE')
                 AND (c.relname,a.attname) NOT IN (('users','status'),('roles','name')))
             OR (has_column_privilege('atlas_admin', c.oid, a.attnum, 'INSERT')
                 AND c.relname NOT IN ('iam_events','role_permissions')
                 AND (c.relname,a.attname) NOT IN (('users','name'),('users','email'),('users','status'),
                     ('roles','name'),('external_identities','user_id'),('external_identities','issuer'),
                     ('external_identities','subject'),('user_roles','user_id'),('user_roles','role_id'))))
    ) THEN
        RAISE EXCEPTION 'excess administration privileges' USING ERRCODE='42501';
    END IF;
END
$$;
