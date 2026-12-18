-- name: LockPolicy :exec
SELECT pg_advisory_xact_lock(28004);

-- name: Administrator :one
SELECT u.authentication_cutoff, atlas_auth.full_admin(u.id)::boolean AS allowed,
    ARRAY(SELECT permission FROM atlas_auth.effective_permissions WHERE user_id=u.id)::text[] AS held
FROM atlas_auth.users u JOIN atlas_auth.external_identities i ON u.id=i.user_id
WHERE u.id=$1 AND i.issuer=$2 AND i.subject=$3 AND i.retired_at IS NULL AND u.status='active'
    AND EXISTS(SELECT FROM atlas_auth.policy_activation);

-- name: Users :many
SELECT id,name,email,status,version FROM atlas_auth.users ORDER BY name,id;

-- name: Roles :many
SELECT r.id,r.name,r.version,
    ARRAY(SELECT permission FROM atlas_auth.role_permissions WHERE role_id=r.id ORDER BY permission)::text[] AS permissions
FROM atlas_auth.roles r WHERE retired_at IS NULL ORDER BY r.name,r.id;

-- name: Permissions :many
SELECT name FROM atlas_auth.permissions ORDER BY name;

-- name: Assignments :many
SELECT a.user_id,a.role_id,a.assignment_id::text AS assignment
FROM atlas_auth.user_roles a JOIN atlas_auth.roles r ON r.id=a.role_id
WHERE r.retired_at IS NULL ORDER BY a.user_id,a.role_id;

-- name: CreateUser :one
INSERT INTO atlas_auth.users(name,email,status) VALUES($1,$2,'active') RETURNING id;

-- name: Link :exec
INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES($1,$2,$3);

-- name: SetStatus :execrows
UPDATE atlas_auth.users u SET status=sqlc.arg(new_status)
WHERE u.id=$1 AND u.version=$2 AND u.status=sqlc.arg(previous)
    AND (sqlc.arg(new_status)::text='inactive' OR EXISTS (
        SELECT FROM atlas_auth.external_identities WHERE user_id=u.id AND retired_at IS NULL));

-- name: CreateRole :one
INSERT INTO atlas_auth.roles(name) VALUES($1) RETURNING id;

-- name: EditRole :exec
UPDATE atlas_auth.roles SET name=$2 WHERE id=$1;

-- name: CurrentRole :one
SELECT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=sqlc.arg(actor) AND role_id=r.id) AS shared,
    ARRAY(SELECT permission FROM atlas_auth.role_permissions WHERE role_id=r.id)::text[] AS permissions
FROM atlas_auth.roles r WHERE r.id=sqlc.arg(role_id) AND version=sqlc.arg(version) AND retired_at IS NULL;

-- name: ClearPermissions :exec
DELETE FROM atlas_auth.role_permissions WHERE role_id=$1;

-- name: GrantPermissions :exec
INSERT INTO atlas_auth.role_permissions(role_id,permission) SELECT $1,unnest(sqlc.arg(permissions)::text[]);

-- name: Assign :execrows
INSERT INTO atlas_auth.user_roles(user_id,role_id)
SELECT id,sqlc.arg(role_id)::bigint FROM atlas_auth.users WHERE id=sqlc.arg(user_id) AND status='active';

-- name: Revoke :execrows
DELETE FROM atlas_auth.user_roles WHERE user_id=$1 AND role_id=$2 AND assignment_id=$3;

-- name: StartAudit :exec
SELECT set_config('atlas.iam_correlation',gen_random_uuid()::text,true);

-- name: RecordChange :exec
INSERT INTO audit.iam_events(actor_id,actor_kind,target_type,target_id,action,outcome,safe_changes)
VALUES ($1,'employee',$2,$3,$4,'success',jsonb_build_object('role_id',nullif(sqlc.arg(role_id)::bigint,0)));
