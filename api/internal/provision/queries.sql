-- name: LockPolicy :exec
SELECT pg_advisory_xact_lock(28004);

-- name: CanBootstrap :one
SELECT NOT EXISTS(SELECT FROM atlas_auth.users) AND NOT EXISTS(SELECT FROM atlas_auth.bootstrap)
    AND NOT EXISTS(SELECT FROM atlas_auth.policy_activation)
    AND EXISTS(SELECT FROM atlas_auth.roles WHERE id=3 AND name='Admin' AND version=1 AND retired_at IS NULL)
    AND (NOT EXISTS(SELECT FROM atlas_auth.reference_roles)
        OR EXISTS(SELECT FROM atlas_auth.reference_roles l WHERE l.issuer=$1 AND l.subject=$2 AND role='admin')) AS allowed;

-- name: CreateUser :one
INSERT INTO atlas_auth.users(name,email,status) VALUES($1,$2,'active') RETURNING id;

-- name: Link :exec
INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES($1,$2,$3);

-- name: AssignAdmin :exec
INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES($1,3);

-- name: SealBootstrap :exec
INSERT INTO atlas_auth.bootstrap(user_id) VALUES($1);

-- name: ActivatePolicy :exec
INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;
