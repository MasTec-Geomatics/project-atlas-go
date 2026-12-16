-- name: ReferenceAccess :one
-- The activation, binding, employee state and permission use one snapshot.
SELECT u.id, u.authentication_cutoff, u.status,
       EXISTS (
           SELECT FROM atlas_auth.effective_permissions p
           WHERE p.user_id = u.id AND p.permission = sqlc.arg(permission)::text
             AND EXISTS (SELECT FROM atlas_auth.policy_activation)
       ) AS allowed
FROM atlas_auth.external_identities i
JOIN atlas_auth.users u ON u.id = i.user_id
WHERE i.issuer = sqlc.arg(issuer) AND i.subject = sqlc.arg(subject)
  AND i.retired_at IS NULL;

-- name: DenyPermission :exec
SELECT audit.deny_permission(sqlc.arg(employee)::bigint, sqlc.arg(capability)::text, sqlc.arg(reason)::text);
