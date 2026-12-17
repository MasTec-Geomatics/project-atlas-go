-- name: LockPolicy :exec
SELECT pg_advisory_xact_lock(28004);

-- A negative employee ID separates this lock from the shared policy lock.
-- name: TryRevocationLock :one
SELECT pg_try_advisory_xact_lock(-sqlc.arg(employee)::bigint)::boolean AS acquired;

-- name: StartOperation :one
SELECT set_config('atlas.iam_correlation',gen_random_uuid()::text,true)::text AS operation_id;

-- name: Authority :one
SELECT u.authentication_cutoff, (i.retired_at IS NULL AND atlas_auth.full_admin(u.id))::boolean AS authorized
FROM atlas_auth.users u JOIN atlas_auth.external_identities i ON i.user_id=u.id
WHERE u.id=sqlc.arg(actor)::bigint AND i.issuer=sqlc.arg(issuer)::text AND i.subject=sqlc.arg(subject)::text
AND EXISTS(SELECT FROM atlas_auth.policy_activation);

-- name: Receipt :one
SELECT r.operation_id::text AS operation_id, r.user_id, r.version, coalesce(r.enrollment_id::text,'')::text AS enrollment_id,
    CASE WHEN e.action='invite' AND r.state IN ('pending','ambiguous','sent')
        AND (e.state='expired' OR (e.state<>'confirmed' AND e.expires_at<=clock_timestamp()))
        THEN 'expired' ELSE r.state END::text AS state, r.request_hash
FROM atlas_auth.lifecycle_receipts r LEFT JOIN atlas_auth.enrollments e ON e.id=r.enrollment_id
WHERE r.actor_scope=$1 AND r.key_hash=$2;

-- name: SaveReceipt :exec
INSERT INTO atlas_auth.lifecycle_receipts (actor_scope,key_hash,request_hash,operation_id,user_id,version,enrollment_id,state)
VALUES ($1,$2,$3,current_setting('atlas.iam_correlation')::uuid,$4,$5,nullif(sqlc.arg(enrollment)::text,'')::uuid,sqlc.arg(state));

-- name: Employee :one
SELECT u.status, u.version, u.authentication_cutoff,
    EXISTS(SELECT FROM atlas_auth.effective_permissions ep JOIN atlas_auth.permissions p ON p.name=ep.permission
        WHERE ep.user_id=u.id AND p.administrative) AS privileged,
    NOT EXISTS(SELECT FROM atlas_auth.external_identities i WHERE i.user_id=u.id AND i.retired_at IS NULL) AS unlinked
FROM atlas_auth.users u WHERE u.id=$1;

-- name: CreateEmployee :one
INSERT INTO atlas_auth.users (name,email) VALUES ($1,$2) RETURNING id;

-- name: EditEmployee :exec
UPDATE atlas_auth.users SET name=$2,email=$3 WHERE id=$1;

-- name: SetStatus :exec
UPDATE atlas_auth.users SET status=$2 WHERE id=$1;

-- name: TouchEmployee :exec
UPDATE atlas_auth.users SET updated_at=clock_timestamp() WHERE id=$1;

-- name: ActiveLink :one
SELECT issuer,subject FROM atlas_auth.external_identities WHERE id=$1 AND user_id=$2 AND retired_at IS NULL;

-- name: PairExists :one
SELECT EXISTS(SELECT FROM atlas_auth.external_identities WHERE issuer=$1 AND subject=$2);

-- name: AddLink :exec
INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES ($1,$2,$3);

-- name: RetireLink :execrows
UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE id=$1 AND user_id=$2 AND retired_at IS NULL;

-- name: ReleaseExpired :exec
UPDATE atlas_auth.enrollments SET state='expired'
WHERE state IN ('pending','sent','ambiguous','proved','awaiting_approval') AND expires_at<=clock_timestamp()
    AND (user_id=$1 OR (issuer=$2 AND subject=$3));

-- name: OpenEnrollment :one
INSERT INTO atlas_auth.enrollments(user_id,action,issuer,subject,link_id,requested_by,independent,expires_at,state)
VALUES ($1,$2,$3,$4,nullif(sqlc.arg(link)::bigint,0),sqlc.arg(requester),sqlc.arg(independent),
    clock_timestamp() + interval '24 hours',sqlc.arg(state)) RETURNING id::text AS enrollment_id;

-- name: CurrentEnrollment :one
SELECT e.user_id,e.action,e.issuer,e.subject,coalesce(e.link_id,0)::bigint AS link_id,e.requested_by,e.independent,
       e.state,atlas_auth.full_admin(e.requested_by)::boolean AS requester_authorized
FROM atlas_auth.enrollments e WHERE e.id=sqlc.arg(enrollment)::text::uuid AND e.expires_at>clock_timestamp();

-- name: Prove :execrows
UPDATE atlas_auth.enrollments SET state='proved',subject=sqlc.arg(subject),
    expires_at=least(expires_at,sqlc.arg(proof_expires)::timestamptz)
WHERE id=sqlc.arg(enrollment)::text::uuid AND state IN ('sent','pending') AND expires_at>clock_timestamp();

-- name: Confirm :execrows
UPDATE atlas_auth.enrollments SET state='confirmed'
WHERE id=sqlc.arg(enrollment)::text::uuid AND state IN ('proved','awaiting_approval') AND expires_at>clock_timestamp();

-- name: Invitation :one
SELECT e.issuer,e.subject,u.email,e.expires_at
FROM atlas_auth.enrollments e JOIN atlas_auth.users u ON e.user_id=u.id
WHERE e.id=sqlc.arg(enrollment)::text::uuid AND e.action='invite' AND e.state IN ('pending','ambiguous')
    AND e.expires_at>clock_timestamp() AND u.status='pending';

-- name: InvitationResult :exec
-- Keep delivery evidence even when a concurrent edit expired the challenge.
WITH challenge AS (
    UPDATE atlas_auth.enrollments e SET state=sqlc.arg(state)::text
    WHERE e.id=sqlc.arg(enrollment)::text::uuid AND e.state IN ('pending','ambiguous') AND e.state<>sqlc.arg(state)::text
        AND e.expires_at>clock_timestamp()
), changed AS (
    UPDATE atlas_auth.lifecycle_receipts r SET state=sqlc.arg(state)::text
    WHERE r.enrollment_id=sqlc.arg(enrollment)::text::uuid AND r.operation_id=sqlc.arg(operation)::text::uuid
        AND r.state IN ('pending','ambiguous') AND r.state<>sqlc.arg(state)::text
    RETURNING r.user_id
)
INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,outcome,reason_code,correlation_id,safe_changes)
SELECT 'service','invitation_adapter','employee',c.user_id::text,'provider_invitation',
    CASE WHEN sqlc.arg(state)::text='sent' THEN 'success' ELSE sqlc.arg(state)::text END,
    'provider_result',sqlc.arg(operation)::text::uuid,jsonb_build_object('after',sqlc.arg(state)::text)
FROM changed c;

-- name: Accounts :many
SELECT issuer,subject FROM atlas_auth.external_identities WHERE user_id=$1 AND retired_at IS NULL;

-- name: CurrentRevocation :one
SELECT EXISTS(
    SELECT FROM atlas_auth.users u
    JOIN atlas_auth.provider_revocations r ON r.user_id=u.id AND r.operation_id=u.deactivation_id
    WHERE u.id=sqlc.arg(employee)::bigint AND u.status='inactive'
        AND r.operation_id=sqlc.arg(operation)::text::uuid AND r.state='pending'
);

-- name: RevocationResult :exec
WITH changed AS (
    UPDATE atlas_auth.provider_revocations e SET state=sqlc.arg(state)::text
    WHERE operation_id=sqlc.arg(operation)::text::uuid AND user_id=sqlc.arg(employee)::bigint
    RETURNING e.user_id AS employee_id,e.operation_id AS op,e.state AS result
)
INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,outcome,reason_code,correlation_id,safe_changes)
SELECT 'service','session_adapter','employee',c.employee_id::text,'provider_revocation',
    CASE WHEN c.result='confirmed' THEN 'success' ELSE 'pending' END,
    'provider_result',c.op,jsonb_build_object('after',c.result)
FROM changed c;

-- name: RecordDecision :exec
INSERT INTO audit.iam_events(actor_id,actor_kind,service_principal,target_type,target_id,action,outcome,reason_code,safe_changes)
SELECT binding.actor,
    CASE WHEN binding.actor IS NOT NULL THEN 'employee'
         WHEN sqlc.arg(verified_proof)::boolean THEN 'service' ELSE 'unauthenticated' END,
    CASE WHEN binding.actor IS NULL AND sqlc.arg(verified_proof)::boolean THEN 'provider_proof' END,
    'employee',sqlc.arg(target)::text,sqlc.arg(action),sqlc.arg(outcome),sqlc.arg(reason)::text,
    jsonb_build_object('requested_by',nullif(sqlc.arg(requested_by)::bigint,0),
        'before',sqlc.arg(prior)::jsonb,'after',sqlc.arg(following)::jsonb)
FROM (SELECT (SELECT i.user_id FROM atlas_auth.external_identities i
    WHERE i.user_id=sqlc.arg(actor)::bigint AND i.issuer=sqlc.arg(issuer)::text
    AND i.subject=sqlc.arg(subject)::text) AS actor) AS binding;

-- name: NextProviderRetry :one
SELECT r.operation_id::text AS operation_id,r.user_id,r.link_ids,
    coalesce(r.enrollment_id::text,'')::text AS enrollment_id,
    coalesce(r.issuer,'')::text AS issuer,coalesce(r.recipient,'')::text AS recipient
FROM atlas_auth.provider_retries r
WHERE r.due_at<=now() AND (r.enrollment_id IS NOT NULL OR EXISTS(
    SELECT FROM atlas_auth.users u JOIN atlas_auth.provider_revocations v
        ON v.user_id=u.id AND v.operation_id=u.deactivation_id
    WHERE u.id=r.user_id AND u.status='inactive' AND v.operation_id=r.operation_id AND v.state='pending'
))
ORDER BY r.enrollment_id IS NOT NULL,r.due_at
LIMIT 1 FOR UPDATE OF r SKIP LOCKED;

-- name: RevocationAccounts :many
SELECT issuer,subject FROM atlas_auth.external_identities
WHERE user_id=$1 AND id=ANY(sqlc.arg(links)::bigint[]);

-- name: FinishProviderRetry :exec
UPDATE atlas_auth.provider_retries SET confirmed=$1
WHERE operation_id=sqlc.arg(operation)::text::uuid AND user_id=$2;
