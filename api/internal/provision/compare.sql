-- Read-only owner report. The comparison keeps each exact pair separate:
-- an employee-wide union on the legacy side could hide a new grant to a
-- previously limited sign-in. Employee 0 denotes unresolved identity.
WITH legacy AS (
    SELECT issuer, subject,
           bool_or(role IN ('admin', 'maintainer', 'operator')) AS operates,
           bool_or(role IN ('admin', 'maintainer')) AS maintains,
           bool_or(role = 'admin') AS administers
    FROM atlas_auth.reference_roles
    GROUP BY issuer, subject
), pairs AS (
    SELECT coalesce(i.user_id, 0) AS employee_id,
           encode(sha256(convert_to(jsonb_build_array(issuer, subject)::text, 'UTF8')), 'hex') AS pair_ref,
           CASE WHEN i.user_id IS NULL THEN 'unmapped'
                WHEN i.retired_at IS NOT NULL THEN 'retired'
                WHEN u.status <> 'active' THEN u.status
                WHEN l.issuer IS NULL THEN 'new'
                WHEN count(*) FILTER (WHERE i.retired_at IS NULL) OVER (PARTITION BY i.user_id) > 1 THEN 'multiple'
                ELSE 'linked' END AS state,
           CASE WHEN l.issuer IS NULL THEN ARRAY[]::text[] ELSE ARRAY['view_reference'] END
             || CASE WHEN l.operates THEN ARRAY['submit_loads', 'cancel_loads', 'check_sources'] ELSE ARRAY[]::text[] END
             || CASE WHEN l.maintains THEN ARRAY['inspect_sources', 'import_sources', 'edit_sources'] ELSE ARRAY[]::text[] END
             || CASE WHEN l.administers THEN ARRAY['manage_registry'] ELSE ARRAY[]::text[] END AS previous,
           ARRAY(SELECT permission FROM atlas_auth.effective_permissions p
                 WHERE p.user_id = i.user_id AND i.retired_at IS NULL) AS proposed
    FROM legacy l FULL JOIN atlas_auth.external_identities i USING (issuer, subject)
    LEFT JOIN atlas_auth.users u ON u.id = i.user_id
), differences AS (
    SELECT employee_id, pair_ref, state,
           ARRAY(SELECT unnest(previous) EXCEPT SELECT unnest(proposed) ORDER BY 1) AS missing,
           ARRAY(SELECT unnest(proposed) EXCEPT SELECT unnest(previous) ORDER BY 1) AS expanded
    FROM pairs
)
SELECT employee_id, pair_ref, state, missing, expanded,
       state <> 'linked' OR cardinality(missing) > 0 OR cardinality(expanded) > 0 AS requires_review
FROM differences ORDER BY employee_id, pair_ref;
