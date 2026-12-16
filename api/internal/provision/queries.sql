-- name: StartCorrelation :exec
SELECT set_config('atlas.iam_correlation', gen_random_uuid()::text, true);

-- name: LockProvisioning :exec
-- Serialize reviewed changes with legacy SQL grants, including an empty bootstrap.
LOCK TABLE atlas_auth.bootstrap, atlas_auth.users, atlas_auth.external_identities,
    atlas_auth.reference_roles IN SHARE ROW EXCLUSIVE MODE;

-- name: BootstrapSealed :one
SELECT EXISTS (SELECT FROM atlas_auth.bootstrap);

-- name: EnsureAdministrator :exec
INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by)
VALUES ($1, $2, 'admin', session_user)
ON CONFLICT DO NOTHING;

-- name: SealBootstrap :exec
INSERT INTO atlas_auth.bootstrap (user_id) VALUES ($1);

-- name: PairGrants :one
SELECT EXISTS (SELECT FROM atlas_auth.reference_roles r WHERE r.issuer = $1 AND r.subject = $2) AS assigned,
       EXISTS (SELECT FROM atlas_auth.reference_roles r WHERE r.issuer = $1 AND r.subject = $2 AND role = 'admin') AS admin,
       EXISTS (SELECT FROM atlas_auth.reference_roles WHERE role = 'admin') AS any_admin;

-- name: LinkedUser :one
SELECT u.id, u.name, u.email, u.authentication_cutoff,
       u.status = 'active' AND i.retired_at IS NULL AS active
FROM atlas_auth.external_identities i
JOIN atlas_auth.users u ON i.user_id = u.id
WHERE i.issuer = $1 AND i.subject = $2;

-- name: ActiveEmployee :one
SELECT authentication_cutoff FROM atlas_auth.users WHERE id = $1 AND status = 'active';

-- name: CreateEmployee :one
INSERT INTO atlas_auth.users (name, email, status) VALUES ($1, $2, 'active') RETURNING id;

-- name: AddIdentity :exec
INSERT INTO atlas_auth.external_identities (issuer, subject, user_id) VALUES ($1, $2, $3);

-- name: CopyGrants :execrows
INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by)
SELECT sqlc.arg(new_issuer)::text, sqlc.arg(new_subject)::text, role, session_user
FROM atlas_auth.reference_roles r
WHERE r.issuer = sqlc.arg(old_issuer) AND r.subject = sqlc.arg(old_subject);

-- name: RetireIdentity :execrows
UPDATE atlas_auth.external_identities SET retired_at = clock_timestamp()
WHERE issuer = $1 AND subject = $2 AND user_id = $3 AND retired_at IS NULL;

-- name: AdvanceCutoff :exec
UPDATE atlas_auth.users SET authentication_cutoff = clock_timestamp(), updated_at = clock_timestamp()
WHERE id = $1;

-- name: RecordDecision :exec
INSERT INTO audit.iam_events
    (actor_id, actor_kind, service_principal, target_type, target_id, action, outcome, reason_code, safe_changes)
VALUES (NULLIF(sqlc.arg(actor)::bigint,0),
    CASE WHEN sqlc.arg(actor)::bigint = 0 THEN 'service' ELSE 'employee' END,
    CASE WHEN sqlc.arg(actor)::bigint = 0 THEN session_user END,
    'employee', sqlc.arg(target)::text, sqlc.arg(action), sqlc.arg(outcome), sqlc.arg(reason)::text,
    jsonb_build_object('approval', sqlc.arg(approval)::text));
