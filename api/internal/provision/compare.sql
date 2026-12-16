-- Read-only owner report. The comparison keeps each exact pair separate:
-- an employee-wide union on the legacy side could hide a new grant to a
-- previously limited sign-in. Employee 0 denotes unresolved identity.
WITH legacy AS (
    SELECT issuer, subject, array_agg(role ORDER BY role) AS legacy_roles,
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
                WHEN b.identity_id IS NULL THEN 'new'
                ELSE 'linked' END AS state,
           coalesce(l.legacy_roles, ARRAY[]::text[]) AS legacy_roles,
           CASE WHEN b.identity_id IS NULL OR l.issuer IS NULL THEN ARRAY[]::text[]
             ELSE ARRAY['view_reference']
             || CASE WHEN l.operates THEN ARRAY['submit_loads', 'cancel_loads', 'check_sources'] ELSE ARRAY[]::text[] END
             || CASE WHEN l.maintains THEN ARRAY['inspect_sources', 'import_sources', 'edit_sources'] ELSE ARRAY[]::text[] END
             || CASE WHEN l.administers THEN ARRAY['manage_registry'] ELSE ARRAY[]::text[] END
           END AS previous,
           ARRAY(SELECT permission FROM atlas_auth.effective_permissions p
                 WHERE p.user_id = i.user_id AND i.retired_at IS NULL) AS proposed
    FROM legacy l FULL JOIN atlas_auth.external_identities i USING (issuer, subject)
    LEFT JOIN atlas_auth.phase3_links b ON b.identity_id = i.id
    LEFT JOIN atlas_auth.users u ON u.id = i.user_id
), differences AS (
    SELECT employee_id, pair_ref, state, legacy_roles,
           ARRAY(SELECT unnest(previous) EXCEPT SELECT unnest(proposed) ORDER BY 1) AS missing,
           ARRAY(SELECT unnest(proposed) EXCEPT SELECT unnest(previous) ORDER BY 1) AS expanded
    FROM pairs
)
SELECT employee_id, pair_ref, state, missing, expanded,
       state <> 'linked' OR cardinality(missing) > 0 OR cardinality(expanded) > 0 AS requires_review,
       legacy_roles
FROM differences ORDER BY employee_id, pair_ref;
