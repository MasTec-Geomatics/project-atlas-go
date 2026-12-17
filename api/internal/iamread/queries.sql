-- name: Employees :many
SELECT u.id, u.version, u.name, u.email, u.status,
       coalesce((SELECT e.state FROM atlas_auth.external_effects e
                 WHERE e.user_id=u.id AND e.kind='database_suspension'
                    AND (e.state='pending' OR e.operation_id=u.deactivation_id)
                 ORDER BY (e.state='pending') DESC LIMIT 1), 'none')::text AS database_suspension,
       ARRAY(SELECT DISTINCT e.kind FROM atlas_auth.external_effects e
             WHERE e.user_id = u.id AND e.state = 'pending' ORDER BY e.kind)::text[] AS pending_effects
FROM atlas_auth.users u WHERE u.id > sqlc.arg(after_id)::bigint
ORDER BY u.id LIMIT 100;

-- name: Roles :many
SELECT r.id, r.version, r.name, (r.retired_at IS NOT NULL)::boolean AS retired,
       ARRAY(SELECT rp.permission FROM atlas_auth.role_permissions rp
             WHERE rp.role_id = r.id ORDER BY rp.permission)::text[] AS permissions
FROM atlas_auth.roles r WHERE r.id > sqlc.arg(after_id)::bigint
ORDER BY r.id LIMIT 100;

-- name: Permissions :many
SELECT name, administrative FROM atlas_auth.permissions ORDER BY name;

-- name: Links :many
SELECT id, issuer, subject, (retired_at IS NOT NULL)::boolean AS retired
FROM atlas_auth.external_identities WHERE user_id = $1 ORDER BY id;

-- name: Enrollments :many
SELECT id::text AS id, action, requested_by, expires_at,
       CASE WHEN expires_at <= statement_timestamp() AND state <> 'confirmed'
            THEN 'expired' ELSE state END::text AS state
FROM atlas_auth.enrollments WHERE user_id = $1 ORDER BY expires_at DESC, id;

-- name: Assignments :many
-- Keep the instance ID available for revocation even when the role or
-- employee cannot currently contribute permissions. One snapshot covers both.
SELECT a.assignment_id::text AS assignment_id, a.role_id, r.version, r.name,
       ARRAY(SELECT rp.permission FROM atlas_auth.role_permissions rp
             WHERE rp.role_id = r.id AND r.retired_at IS NULL AND u.status = 'active'
               AND (u.authentication_cutoff IS NULL OR
                    (isfinite(u.authentication_cutoff) AND u.authentication_cutoff <= statement_timestamp()))
               AND EXISTS (SELECT FROM atlas_auth.policy_activation)
               AND EXISTS (SELECT FROM atlas_auth.external_identities i
                           WHERE i.user_id = a.user_id AND i.retired_at IS NULL)
             ORDER BY rp.permission)::text[] AS permissions
FROM atlas_auth.user_roles a
JOIN atlas_auth.roles r ON r.id = a.role_id
JOIN atlas_auth.users u ON u.id = a.user_id
WHERE a.user_id = $1 ORDER BY a.role_id;

-- name: Audit :many
-- Direct database writes can supply arbitrary text. Never copy unconstrained
-- fields, provider data, service principals or change documents to the client.
SELECT e.id, e.occurred_at, coalesce(e.actor_id, 0)::bigint AS actor_id, e.actor_kind,
       CASE WHEN e.action IN (
           'authorize', 'bootstrap', 'adopt', 'recovery_admin', 'migrate', 'provision',
           'create_role', 'edit_role', 'retire_role', 'assign_role', 'revoke_role', 'policy_change',
           'create_employee', 'edit_employee', 'deactivate', 'reactivate', 'lifecycle_change',
           'invite', 'prove', 'confirm', 'link', 'unlink', 'recover', 'provider_invitation', 'provider_revocation',
           'invitation_revocation','database_create','database_assign','database_reset','database_disable',
           'database_remove','database_reenable','database_setup','database_rotate','database_request',
           'database_execute','database_inspect','database_read',
           'users.insert', 'users.update', 'external_identities.insert', 'external_identities.update',
           'reference_roles.insert', 'reference_roles.update', 'reference_roles.delete', 'bootstrap.insert',
           'roles.insert', 'roles.update', 'permissions.insert', 'policy_activation.insert',
           'user_roles.insert', 'user_roles.update', 'user_roles.delete',
           'role_permissions.insert', 'role_permissions.update', 'role_permissions.delete'
       ) THEN e.action ELSE 'unknown' END::text AS action,
       CASE WHEN e.outcome IN ('success', 'unchanged', 'denied', 'failed', 'pending', 'ambiguous', 'unsupported', 'uncertain', 'not_applicable')
            THEN e.outcome ELSE 'unknown' END::text AS outcome,
       CASE WHEN e.target_type IN (
           'employee', 'role', 'permission', 'users', 'external_identities', 'bootstrap', 'reference_roles',
           'roles', 'user_roles', 'role_permissions', 'permissions', 'policy_activation'
       ) THEN e.target_type ELSE 'unknown' END::text AS target_type,
       CASE WHEN e.target_id ~ '^[0-9]{1,19}$' OR e.target_id IN ('policy','unresolved')
              OR (e.target_type IN ('permission','permissions')
                  AND EXISTS (SELECT FROM atlas_auth.permissions p WHERE p.name = e.target_id))
            THEN e.target_id ELSE 'unknown' END::text AS target_id,
       CASE WHEN e.reason_code IN (
           'approved', 'already_applied', 'invalid_request', 'database_error', 'database_change', 'conflict',
           'invalid_session', 'not_linked', 'inactive', 'missing_permission', 'session_cutoff', 'unavailable',
           'containment','no_managed_account','accepted','rejected','unknown_operation','generation_reconciled','authority_lost','inspect_revoked','verify_reenable','verify_suspension','review_binding','generation_exhausted','inspect_grant','observed','unverified',
           'policy_denied', 'provider_result', 'provider_error'
       ) THEN e.reason_code ELSE '' END::text AS reason_code,
       e.correlation_id::text AS correlation_id
FROM audit.iam_events e
WHERE sqlc.arg(before_id)::bigint = 0 OR e.id < sqlc.arg(before_id)::bigint
ORDER BY e.id DESC LIMIT 100;
