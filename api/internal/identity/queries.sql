-- name: ReferenceAccess :one
-- Keep link, employee and legacy grant decisions on a single snapshot.
SELECT u.id, u.authentication_cutoff, u.status,
       EXISTS (
           SELECT FROM atlas_auth.reference_roles r
           WHERE r.issuer = i.issuer AND r.subject = i.subject
             AND r.role = ANY(sqlc.arg(roles)::text[])
       ) AS allowed
FROM atlas_auth.external_identities i
JOIN atlas_auth.users u ON u.id = i.user_id
WHERE i.issuer = sqlc.arg(issuer) AND i.subject = sqlc.arg(subject)
  AND i.retired_at IS NULL;
