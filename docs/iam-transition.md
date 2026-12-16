# Reviewed transition to application roles

Use this procedure only in an authorized, isolated candidate. Follow the
[backup, inventory and rollback gates](iam-roadmap.md#migration-and-rollback)
and the [identity command safeguards](identity-foundation.md#reviewed-host-procedure).
After a restore, keep provisioning closed until
[employee ID allocation safety](identity-foundation.md#employee-ids-after-restore)
is verified. Use fresh target and approver proofs and an out-of-band approval
ticket for the exact employee, sign-in pairs and grant. Never infer identity
or consent from matching contact details.

## Prepare the candidate

Freeze legacy writers and drain old requests and streams before the final
copy. Preserve the complete evidence and apply the forward migrations through
00009 before running any provisioning command. Keep identity and grant
writers stopped through the snapshot. Migration 00009 records the IDs of
unretired links to active employees with a usable cutoff. If provisioning
has already changed this state, rebuild the candidate from the protected
Phase 3 copy before taking the snapshot. Migration 00007 requires both
policy edge tables to be idle for writes. If the lock is unavailable, drain writers and retry the forward
migration. Keep old ingress disabled and the new pair private. The new API
requires graph activation and never falls back to legacy roles. Activation
freezes legacy grants in PostgreSQL. It does **not** approve a traffic switch.

Keep the trusted host login separate and enable these privileges only for
the controlled window. Use READ COMMITTED. Grant CONNECT to `atlas` and
USAGE on `atlas_auth` and `audit`. The following table lists host privileges
on `atlas_auth` objects unless qualified otherwise.

| Object | Host privileges |
| --- | --- |
| `users`, `external_identities`, `bootstrap`, `policy_activation`, `user_roles` | SELECT, INSERT |
| `external_identities` | UPDATE on `retired_at` only |
| `reference_roles`, `phase3_links`, `permissions`, `roles`, `role_permissions`, `effective_permissions`, `seed_permissions`, `seed_assignments`, `recovery_seal` | SELECT |
| `full_admin(bigint)` | EXECUTE |
| `audit.iam_events` | INSERT |

The API permission check needs CONNECT, USAGE on both schemas, SELECT on
the link and employee lookup columns, `effective_permissions` and
`policy_activation`, plus EXECUTE on
`audit.deny_permission(bigint,text,text)`. This denial function gives no
access to read or edit history. Do not provide the host login to any service.

## Activate and backfill

Use one approved host request per operation. The command serializes changes
with the policy and legacy writers before checking current authority.

1. **Fresh bootstrap.** Use `action` of `bootstrap` with the verified legacy
   admin pair if legacy administrators exist. Otherwise use the owner-designated
   first administrator. Employee, link, seed Admin assignment, bootstrap seal,
   activation and audit commit together. No legacy role is inserted.
2. **Existing Phase 3 seal.** Instead of bootstrap, use `adopt` with the
   permanent `user_id` and an existing active, linked legacy administrator
   pair after explicit review of new administrative authority. Adoption
   creates no employee, link or second seal. Both activation paths require an
   empty assignment graph and are closed permanently by activation.
3. **Second administrator.** Use `link` for a second reviewed legacy admin
   with `seed_role` of `admin`. On a fresh installation with no legacy rows
   use `recovery_admin` for the owner-approved new recovery employee, with
   name and email, no `user_id` or `seed_role`. This works only with one
   full administrator and one historical seed Admin assignment. A second employee with full authority
   closes this path permanently, including through custom roles. Revocation
   never reopens it. Test both sign-ins before switching. If a
   legacy installation lacks an eligible recovery administrator, stop for
   owner-controlled recovery.
4. **Other reviewed legacy pairs.** Use `link` after verifying each pair.
   Reuse the same permanent ID for another pair only with explicit verified
   approval. Omit `seed_role` to add no assignment. For reviewed legacy
   maintainers use `maintainer`. Legacy viewers and operators receive
   no automatic grants. Use `standard` only with general access approval.
   Any separate elevation requires explicit policy administration. Leave
   disputed, duplicate or unverifiable mappings denied pending owner review.
   A linked pair shares the employee's entire current permission union.
5. **Provider migration.** Use `migrate` with `user_id`, `previous_issuer`,
   `previous_subject` and the verified destination `issuer` and `subject`.
   The destination must have no existing link, even a retired one.
   Assignments remain with the employee. The old link is retired and the
   session cutoff advances atomically. Authenticate again after the change.

Only bootstrap and adoption use the target proof alone. Every other action
requires `approver_id` and `approver_token` for a different active linked
employee with full administrative authority. The approver must hold all
permissions delegated by a seed assignment. A seed selector identifies an
original template by ID. Backfill refuses edited or retired templates and
checks the permission set against the frozen snapshot. Repeating a live
grant is idempotent. The decision records the seed role ID and whether
the link and assignment were created. Replaying a link without changing
either produces an `unchanged` decision. A historical seed assignment cannot be recreated by
host replay after revocation. Reconcile every uncertain commit against the
activation, employee, links, assignments, receipts and audit before retrying.

## Compare before opening traffic

Run [compare.sql](../api/internal/provision/compare.sql) as the host operator
against the frozen candidate. Retain the output with the protected inventory.
A failed report or any unresolved row blocks cutover. The report uses a SHA-256
digest of the JSON issuer and subject tuple, matching the database audit format.
Employee ID zero marks an unmapped pair. Compare counts against the union of
distinct legacy and linked pairs. Review every employee with multiple pairs
as well as every inactive, retired, new or unmapped pair.

The report lists frozen grants in `legacy_roles` separately. Only pairs
eligible in the Phase 3 snapshot contribute previous permissions. A newly
linked or reactivated viewer gaining `view_reference` shows an expansion.
Compare each pair separately. Combining old rights across pairs
could conceal an expansion. Review both `missing` and `expanded`, including
new administrative and database management powers. Treat `requires_review`
as an exception queue. Record an owner decision and evidence for every
exception, resolve missing legitimate access, rerun after any changes and
retain the final comparison. No report row grants access. Verify negative
cases and both administrator sessions before seeking cutover approval.
