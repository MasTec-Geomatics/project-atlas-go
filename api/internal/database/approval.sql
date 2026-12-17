-- name: BindTransaction :one
SELECT pg_catalog.pg_current_xact_id()::text AS xid,
    pg_catalog.pg_backend_pid()::integer AS backend,
    pg_catalog.set_config('atlas.approval_nonce',sqlc.arg(nonce)::text,true)::text AS bound;

-- name: Approve :exec
SELECT atlas_auth.approve_transaction(sqlc.arg(xid)::text,sqlc.arg(backend)::integer,
    sqlc.arg(digest)::bytea,sqlc.arg(decision)::jsonb);
