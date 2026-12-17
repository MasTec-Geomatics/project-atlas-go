-- name: Inspect :one
SELECT atlas_iam.inspect(sqlc.arg(employee)::bigint)::jsonb AS observation;

-- name: SecureSession :one
SELECT (current_user = 'atlas_iam_executor' AND session_user = current_user
    AND system_user LIKE 'scram-sha-256:%' AND ssl
    AND current_setting('log_parameter_max_length') = '0'
    AND current_setting('log_parameter_max_length_on_error') = '0')::boolean AS secure
FROM pg_catalog.pg_stat_ssl WHERE pid=pg_catalog.pg_backend_pid();

-- name: ApplyChange :one
SELECT atlas_iam.apply_change(sqlc.arg(employee)::bigint,sqlc.arg(operation)::text::uuid,
    sqlc.arg(generation)::bigint,sqlc.arg(action)::text,sqlc.arg(target_group)::text,sqlc.arg(verifier)::text)::text AS outcome;

-- name: Drain :one
SELECT atlas_iam.drain(sqlc.arg(employee)::bigint,sqlc.arg(operation)::text::uuid)::boolean AS terminated;
