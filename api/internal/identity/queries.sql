-- name: HasReferenceRole :one
SELECT EXISTS (
    SELECT 1 FROM atlas_auth.reference_roles
    WHERE issuer = $1 AND subject = $2 AND role = ANY(sqlc.arg(roles)::text[])
);
