-- name: LockPolicy :exec
SELECT pg_advisory_xact_lock(28004);

-- name: StartOperation :one
SELECT set_config('atlas.iam_correlation', gen_random_uuid()::text, true)::text AS operation_id;

-- name: CurrentActor :one
SELECT u.authentication_cutoff,
    (i.retired_at IS NULL AND atlas_auth.full_admin(u.id))::boolean AS authorized,
    ARRAY(SELECT e.permission FROM atlas_auth.effective_permissions e WHERE e.user_id=u.id)::text[] AS permissions
FROM atlas_auth.users u JOIN atlas_auth.external_identities i ON i.user_id=u.id
WHERE u.id = sqlc.arg(actor)::bigint AND i.issuer=sqlc.arg(issuer)::text AND i.subject=sqlc.arg(subject)::text
    AND EXISTS(SELECT FROM atlas_auth.policy_activation);

-- name: Receipt :one
SELECT role_id, version, operation_id::text AS operation_id, request_hash
FROM atlas_auth.policy_receipts WHERE actor_id=$1 AND key_hash=$2;

-- name: SaveReceipt :exec
INSERT INTO atlas_auth.policy_receipts (actor_id, key_hash, request_hash, role_id, version, operation_id)
VALUES ($1, $2, $3, $4, $5, current_setting('atlas.iam_correlation')::uuid);

-- name: CurrentRole :one
SELECT r.version, (r.retired_at IS NOT NULL)::boolean AS retired,
    ARRAY(SELECT p.permission FROM atlas_auth.role_permissions p
        WHERE p.role_id=r.id ORDER BY p.permission)::text[] AS permissions,
    EXISTS(SELECT FROM atlas_auth.user_roles a WHERE a.role_id=r.id AND a.user_id=sqlc.arg(actor)::bigint) AS shared,
    coalesce((SELECT a.assignment_id::text FROM atlas_auth.user_roles a
              WHERE a.role_id=r.id AND a.user_id=sqlc.arg(target)::bigint), '')::text AS assignment_id
FROM atlas_auth.roles r WHERE r.id=sqlc.arg(role_id)::bigint;

-- name: CreateRole :one
INSERT INTO atlas_auth.roles (name) VALUES ($1) RETURNING id;

-- name: UpdateRole :exec
UPDATE atlas_auth.roles SET name=CASE WHEN sqlc.arg(retire)::boolean THEN name ELSE sqlc.arg(new_name)::text END,
    retired_at=CASE WHEN sqlc.arg(retire)::boolean THEN clock_timestamp() END
WHERE id=sqlc.arg(role_id)::bigint;

-- name: DropPermissions :exec
DELETE FROM atlas_auth.role_permissions WHERE role_id=$1
    AND NOT (permission=ANY(coalesce(sqlc.arg(desired)::text[], '{}'::text[])));

-- name: AddPermissions :exec
INSERT INTO atlas_auth.role_permissions (role_id, permission)
SELECT sqlc.arg(role_id)::bigint, unnest(sqlc.arg(desired)::text[]) ON CONFLICT DO NOTHING;

-- name: AssignRole :execrows
INSERT INTO atlas_auth.user_roles (user_id, role_id)
SELECT u.id, sqlc.arg(role_id)::bigint FROM atlas_auth.users u WHERE u.id=sqlc.arg(user_id)::bigint AND u.status='active';

-- name: RevokeRole :execrows
DELETE FROM atlas_auth.user_roles WHERE user_id=$1 AND role_id=$2
    AND assignment_id::text=sqlc.arg(assignment_id)::text;

-- name: RecordDecision :exec
INSERT INTO audit.iam_events (actor_id, actor_kind, target_type, target_id, action, outcome, reason_code, safe_changes)
SELECT binding.actor, CASE WHEN binding.actor IS NULL THEN 'unauthenticated' ELSE 'employee' END,
       'role', sqlc.arg(target)::text, sqlc.arg(action), sqlc.arg(outcome), sqlc.arg(reason)::text,
       jsonb_build_object('user_id', nullif(sqlc.arg(user_id)::bigint,0),
           'before', sqlc.arg(prior)::jsonb, 'after', sqlc.arg(following)::jsonb)
FROM (SELECT (SELECT i.user_id FROM atlas_auth.external_identities i
    WHERE i.user_id=sqlc.arg(actor)::bigint AND i.issuer=sqlc.arg(issuer)::text
    AND i.subject=sqlc.arg(subject)::text) AS actor) AS binding;

-- name: DenyPolicy :exec
SELECT audit.deny_policy(sqlc.arg(actor)::bigint,sqlc.arg(issuer)::text,sqlc.arg(subject)::text,
    sqlc.arg(role_id)::bigint,sqlc.arg(user_id)::bigint,sqlc.arg(action)::text,sqlc.arg(reason)::text);
