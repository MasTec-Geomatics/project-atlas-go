-- name: LockPolicy :exec
SELECT pg_advisory_xact_lock(28004);

-- name: LockAccount :exec
SELECT pg_advisory_xact_lock(28006,hashint8(sqlc.arg(employee)::bigint));

-- name: Authority :one
SELECT i.id AS link,u.authentication_cutoff,
    EXISTS(SELECT FROM atlas_auth.effective_permissions p WHERE p.user_id=u.id AND p.permission='manage_database') AS manager,
    EXISTS(SELECT FROM atlas_auth.effective_permissions p WHERE p.user_id=u.id AND p.permission='use_application') AS employee
FROM atlas_auth.users u JOIN atlas_auth.external_identities i ON i.user_id=u.id
WHERE i.issuer=$1 AND i.subject=$2 AND u.id=$3 AND i.retired_at IS NULL
AND u.status='active' AND EXISTS(SELECT FROM atlas_auth.policy_activation);

-- name: Eligible :one
SELECT EXISTS(SELECT FROM atlas_auth.users u JOIN atlas_auth.external_identities i ON i.user_id=u.id
    WHERE u.id=sqlc.arg(employee)::bigint AND u.status='active' AND i.retired_at IS NULL
    AND (u.authentication_cutoff IS NULL OR u.authentication_cutoff<=clock_timestamp()));

-- name: Current :one
-- Select first. The raising authorization check must never evaluate unrelated history.
WITH candidate AS MATERIALIZED (
    SELECT d.operation_id FROM atlas_auth.database_operations d WHERE d.user_id=$1 AND d.current_intent
)
SELECT * FROM atlas_auth.database_operations WHERE operation_id=(
    SELECT operation_id FROM candidate WHERE atlas_auth.authorized_operation(operation_id)
);

-- name: Receipt :one
-- Select first. The raising authorization check must never evaluate unrelated history.
WITH candidate AS MATERIALIZED (
    SELECT d.operation_id FROM atlas_auth.database_operations d WHERE d.actor_id=sqlc.arg(actor)::bigint AND d.key_hash=$1
)
SELECT * FROM atlas_auth.database_operations WHERE operation_id=(
    SELECT operation_id FROM candidate WHERE atlas_auth.authorized_operation(operation_id)
);

-- name: Lookup :one
SELECT user_id FROM atlas_auth.database_operations WHERE operation_id=sqlc.arg(operation)::text::uuid;

-- name: Supersede :exec
UPDATE atlas_auth.database_operations SET current_intent=false WHERE user_id=$1 AND current_intent;

-- name: Start :one
INSERT INTO atlas_auth.database_operations(user_id,generation,actor_id,actor_link,key_hash,request_hash,action,urgent,
    desired,desired_group,setup_until)
VALUES ($1,$2,sqlc.arg(actor)::bigint,sqlc.arg(link)::bigint,$3,$4,$5,$6,sqlc.arg(want)::text,$7,
    CASE WHEN sqlc.arg(want)::text='setup' AND $7<>'' THEN clock_timestamp()+interval '15 minutes' END)
RETURNING *;

-- name: Consume :one
UPDATE atlas_auth.database_operations SET state='uncertain',next_check=clock_timestamp()+interval '1 minute'
WHERE operation_id=$1 AND current_intent
RETURNING *;

-- name: Due :many
SELECT operation_id::text AS operation_id,urgent FROM atlas_auth.database_operations
WHERE current_intent AND next_check<=clock_timestamp() ORDER BY urgent DESC,next_check;

-- name: CanGrant :one
SELECT EXISTS(SELECT FROM atlas_auth.database_operations d
    JOIN atlas_auth.users u ON d.user_id=u.id
    JOIN atlas_auth.external_identities i ON i.user_id=d.actor_id AND i.id=d.actor_link
    JOIN atlas_auth.users a ON d.actor_id=a.id
    JOIN atlas_auth.effective_permissions p ON p.user_id=d.actor_id
    WHERE d.operation_id=$1 AND i.retired_at IS NULL AND p.permission='manage_database'
      AND u.status='active' AND EXISTS(SELECT FROM atlas_auth.policy_activation)
      AND EXISTS(SELECT FROM atlas_auth.external_identities l WHERE l.user_id=u.id AND l.retired_at IS NULL)
      AND (a.authentication_cutoff IS NULL OR a.authentication_cutoff<=d.requested_at)
      AND (u.authentication_cutoff IS NULL OR u.authentication_cutoff<=d.requested_at));

-- name: CanRedeem :one
SELECT EXISTS(SELECT FROM atlas_auth.database_operations d JOIN atlas_auth.users u ON d.user_id=u.id
    WHERE d.operation_id=$1 AND d.setup_until>clock_timestamp()
        AND (u.authentication_cutoff IS NULL OR u.authentication_cutoff<=d.requested_at));

-- name: Save :one
UPDATE atlas_auth.database_operations SET state=sqlc.arg(result)::text,login=$1,observed=$2,observed_group=$3,
    recovery=sqlc.arg(recovery)::text,
    termination_receipt=termination_receipt OR (desired='disabled' AND sqlc.arg(result)::text='applied' AND $6 AND NOT $5),
    inherited=$4,drift=$5,terminated=$6,attempts=CASE WHEN sqlc.arg(result)::text='failed' OR $2='unknown' THEN least(6,attempts+1) ELSE 0 END,
    next_check=clock_timestamp()+CASE WHEN sqlc.arg(result)::text='failed' OR $2='unknown'
        THEN make_interval(secs=>least(300,5*(1<<least(attempts,6)))) ELSE interval '5 minutes' END
WHERE operation_id=$7 RETURNING *;

-- name: Confirm :exec
UPDATE atlas_auth.database_suspensions SET state='confirmed' WHERE user_id=$1 AND state='pending';

-- name: Contain :exec
SELECT atlas_auth.suspend_database(sqlc.arg(employee)::bigint,sqlc.arg(operation)::uuid);

-- name: Audit :exec
INSERT INTO audit.iam_events(actor_kind,actor_id,service_principal,target_type,target_id,action,outcome,reason_code,
    correlation_id,safe_changes)
SELECT CASE WHEN sqlc.arg(worker)::boolean THEN 'service' WHEN actor.id IS NULL THEN 'unauthenticated' ELSE 'employee' END,
    actor.id,CASE WHEN sqlc.arg(worker)::boolean THEN 'database_control' END,'employee',sqlc.arg(target)::text,
    sqlc.arg(action)::text,sqlc.arg(outcome)::text,sqlc.arg(reason)::text,
    coalesce(sqlc.narg(operation)::uuid,gen_random_uuid()),sqlc.arg(changes)::jsonb
FROM (SELECT (SELECT id FROM atlas_auth.users WHERE id=sqlc.arg(employee)::bigint) AS id) actor;

-- name: LastApplied :one
-- Select first. The raising authorization check must never evaluate unrelated history.
WITH candidate AS MATERIALIZED (
    SELECT d.operation_id FROM atlas_auth.database_operations d WHERE d.user_id=$1 AND d.state='applied' ORDER BY d.generation DESC LIMIT 1
)
SELECT * FROM atlas_auth.database_operations WHERE operation_id=(
    SELECT operation_id FROM candidate WHERE atlas_auth.authorized_operation(operation_id)
);

-- name: SharePolicy :exec
SELECT pg_advisory_xact_lock_shared(28004);

-- name: MarkGrant :exec
UPDATE atlas_auth.database_operations SET recovery='inspect_grant'
WHERE operation_id=$1 AND current_intent;

-- name: ReconcileSuspension :exec
SELECT atlas_auth.reconcile_suspension(sqlc.arg(intent)::uuid,sqlc.arg(retained)::bigint);

-- name: LockActor :exec
SELECT pg_advisory_xact_lock(28007,hashint8(sqlc.arg(actor)::bigint));
