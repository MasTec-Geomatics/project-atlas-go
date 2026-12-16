-- +goose Up
-- The API can report a denial without general access to the audit sink.
-- +goose StatementBegin
CREATE FUNCTION audit.deny_permission(employee bigint, capability text, reason text)
RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    INSERT INTO audit.iam_events
        (actor_id, actor_kind, target_type, target_id, action, outcome, reason_code, safe_changes)
    VALUES (
        nullif(employee, 0),
        CASE WHEN employee = 0 THEN 'unauthenticated' ELSE 'employee' END,
        'permission',
        coalesce((SELECT name FROM atlas_auth.permissions WHERE name = capability), 'unknown'),
        'authorize', 'denied',
        CASE WHEN reason IN ('invalid_session', 'session_cutoff', 'not_linked', 'inactive', 'missing_permission')
            THEN reason ELSE 'unavailable' END,
        '{"before":null,"after":null}'::jsonb
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION audit.deny_permission(bigint,text,text) FROM PUBLIC;
