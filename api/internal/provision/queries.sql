-- name: StartCorrelation :exec
SELECT set_config('atlas.iam_correlation', gen_random_uuid()::text, true);

-- name: LockProvisioning :exec
-- Before any authority read, take the same lock as all policy and legacy writers.
SELECT pg_advisory_xact_lock(28004);

-- name: PolicyState :one
SELECT EXISTS (SELECT FROM atlas_auth.bootstrap) AS sealed,
       EXISTS (SELECT FROM atlas_auth.policy_activation) AS activated,
       EXISTS (SELECT FROM atlas_auth.user_roles) AS assigned;

-- name: InitialRecovery :one
-- A fresh installation has no legacy pair to review. Revoking its second
-- administrator must never reopen this one-time path.
SELECT NOT EXISTS (SELECT FROM atlas_auth.reference_roles)
    AND NOT EXISTS (SELECT FROM atlas_auth.recovery_seal)
    AND (SELECT count(*) FROM atlas_auth.users WHERE atlas_auth.full_admin(id)) = 1
    AND (SELECT count(*) FROM atlas_auth.seed_assignments WHERE role_id = 3) = 1;

-- name: FullAdministrator :one
SELECT atlas_auth.full_admin(sqlc.arg(user_id)::bigint)::boolean;

-- name: CanSeed :one
-- Match the original permission set exactly. A full administrator still
-- cannot delegate permissions they do not currently possess.
SELECT EXISTS (
    SELECT FROM atlas_auth.roles r
    WHERE r.id = sqlc.arg(role_id)::bigint AND r.retired_at IS NULL AND r.version = 1
      AND EXISTS (SELECT FROM atlas_auth.seed_permissions p WHERE p.role_id = r.id)
      AND ARRAY(SELECT permission FROM atlas_auth.seed_permissions p WHERE p.role_id = r.id ORDER BY permission)
        = ARRAY(SELECT permission FROM atlas_auth.role_permissions p WHERE p.role_id = r.id ORDER BY permission)
      AND (sqlc.arg(approver_id)::bigint = 0 OR NOT EXISTS (
          SELECT permission FROM atlas_auth.seed_permissions p WHERE p.role_id = r.id
          EXCEPT
          SELECT permission FROM atlas_auth.effective_permissions e WHERE e.user_id = sqlc.arg(approver_id)::bigint
      ))
      AND (NOT EXISTS (
          SELECT FROM atlas_auth.seed_assignments h WHERE h.user_id = sqlc.arg(user_id)::bigint AND h.role_id = r.id
      ) OR EXISTS (
          SELECT FROM atlas_auth.user_roles u WHERE u.user_id = sqlc.arg(user_id)::bigint AND u.role_id = r.id
      ))
);

-- name: AssignSeed :execrows
INSERT INTO atlas_auth.user_roles (user_id, role_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ActivatePolicy :exec
INSERT INTO atlas_auth.policy_activation (singleton) VALUES (true);

-- name: SealBootstrap :exec
INSERT INTO atlas_auth.bootstrap (user_id) VALUES ($1);

-- name: PairGrants :one
SELECT EXISTS (SELECT FROM atlas_auth.reference_roles r WHERE r.issuer = $1 AND r.subject = $2) AS assigned,
       EXISTS (SELECT FROM atlas_auth.reference_roles r WHERE r.issuer = $1 AND r.subject = $2 AND role = 'admin') AS admin,
       EXISTS (SELECT FROM atlas_auth.reference_roles r WHERE r.issuer = $1 AND r.subject = $2 AND role = 'maintainer') AS maintainer,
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

-- name: RetireIdentity :execrows
UPDATE atlas_auth.external_identities SET retired_at = clock_timestamp()
WHERE issuer = $1 AND subject = $2 AND user_id = $3 AND retired_at IS NULL;

-- name: RecordDecision :exec
INSERT INTO audit.iam_events
    (actor_id, actor_kind, service_principal, target_type, target_id, action, outcome, reason_code, safe_changes)
VALUES (NULLIF(sqlc.arg(actor)::bigint,0),
    CASE WHEN sqlc.arg(actor)::bigint = 0 THEN 'service' ELSE 'employee' END,
    CASE WHEN sqlc.arg(actor)::bigint = 0 THEN session_user END,
    'employee', sqlc.arg(target)::text, sqlc.arg(action), sqlc.arg(outcome), sqlc.arg(reason)::text,
    jsonb_build_object('approval', sqlc.arg(approval)::text,
        'link_created', sqlc.arg(link_created)::boolean,
        'role_id', nullif(sqlc.arg(role_id)::bigint,0),
        'assigned', sqlc.arg(assigned)::boolean));
