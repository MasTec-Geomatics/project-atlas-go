# IAM migration and review roadmap

The owner approved [ADR 0028](adr/0028-centralized-identity-and-access-management.md)
by merging [PR #37](https://github.com/MasTec-Geomatics/project-atlas-go/pull/37)
on 2026-12-16. Phase 3 implements the [identity foundation](identity-foundation.md). Phase 4 implements [application RBAC](application-rbac.md) and the [host transition](iam-transition.md). Phase 5 adds the [administration API](iam-administration.md). Phase 6 adds [database access management](iam-database.md). Environment migration and cutover remain pending. Use the
[independent acceptance contracts](iam-acceptance.md) to start each phase
with its tests.

## Migration and rollback

1. **Inventory and expand.** Inventory each environment separately under
   authorization. Capture a protected backup, all legacy issuer, subject,
   role, grantor and timestamp tuples, known employees, provider mappings,
   active jobs and PostgreSQL logins, memberships and object grants. Verify
   restore with cluster roles captured separately. Use new forward Goose
   migrations in the appropriate independent histories. Leave applied files,
   legacy rows, worker contracts and published data intact.
2. **Resolve identity.** Stage a reviewed mapping from each exact Clerk pair
   to one permanent employee. Reuse it on reruns. Multiple roles for a pair
   share one link. Combine different pairs only with explicit verified approval.
   Preserve unmatched, inactive, duplicate and disputed records for review
   without granting access. Never infer a user from a name or email.
   Keep original source revisions, load actors, grantors and audit text.
   Correlate historical subject-only events only with unique verifiable evidence.
   Label unresolved actors as legacy. Write stable employee IDs for new events,
   with explicit service attribution and backward-compatible actor fields in
   reference. No cross-database foreign key.
3. **Bootstrap.** Under a serialized one-time host provisioning procedure,
   verify owner authorization and control of the designated Clerk pair.
   Prefer confirmed existing administrators. With none, require an explicitly
   designated employee. Atomically create or resolve the active employee,
   link and initial administrator grant, audit the decision and seal bootstrap.
   Phase 4 assigns Admin directly on a new installation. On an existing Phase 3 installation, adopt a verified legacy administrator under the existing seal.
   Replays cannot add or replace admins. No first-sign-in grant or public
   bootstrap endpoint. Test actual sign-in and a second recovery administrator
   before switching. A lockout requires audited owner-controlled recovery
   with verified proof, never reopening automatic enrollment.
4. **Backfill and compare.** Freeze legacy administration during final copy.
   Review the following outcomes per employee. Combine only approved grants.
   Compare effective capabilities and counts in both directions, investigate
   every expansion and require owner resolution of exceptions. Block cutover
   on missing legitimate access decisions or inaccessible administrators.

| Legacy assignment | Target for verified active employees |
| --- | --- |
| admin | Preserve confirmed administrators as Admin after explicit review of new IAM and database management powers |
| maintainer | Preserve Maintainer after verification of reference duties |
| viewer or operator | Remove legacy grants. Offer Standard user only after general access approval. Require a separate explicit elevated grant for any continued reference administration |
| No verified mapping | Preserve evidence with access denied pending resolution |

5. **Switch safely.** Keep one authoritative writer and policy at a time.
   Only the pre-transition Phase 3 API consults legacy grants.
   Stage the Phase 4 pair privately, compare decisions without combining them,
   drain old requests and streams, freeze mutations and disable old ingress
   before enabling centralized policy. Restrict old slots from direct access.
   Switch API and web together. Verify negative cases, existing sessions,
   current worker payloads, QGIS and administrator recovery before reopening.
   Never leave an old authorizer reachable after revocations. Keep legacy
   rows read-only and disconnected from authorization. Any later destructive
   cleanup requires separate approval.
6. **Recover.** Before switching, abandon the candidate and retain the
   unchanged baseline. After switching, roll back only to a pair enforcing
   current identity, revocation and policy semantics. If unavailable, close
   protected traffic and fix forward. Preserve audit and operation receipts.
   Keep provisioning stopped after restore until the owner verifies
   [employee ID allocation safety](identity-foundation.md#employee-ids-after-restore)
   under IAM-8-M05. After isolated restore verify mappings and grants against later changes,
   replay revocations first, invalidate stale setup requests, reconcile
   provider and cluster state and recheck session termination before reopening.
   Never restore privileges from a stale snapshot or retry an uncertain grant
   blindly. Record timing, discrepancies and owner sign-off.

## Review sequence

Each row is one independent PR from refreshed remote main after owner merge
of the preceding PR. Incorporate review corrections, use signed Conventional
Commits, run [quality gates](quality-gates.md) and stop at PR creation.
No stacked work, self-merge, deployment or release. Use the
[isolated workflow](agent-development.md) and keep Claude's acceptance
contracts independent. Start each implementation phase with its regression
cases and demonstrate failure where practical.

| Phase and branch | Requirement and acceptance evidence |
| --- | --- |
| 1 · `docs/identity-access-management` | Architecture and transition. Review the ADR, logical relationships, migration, links and gates. Documentation only. |
| 2 · `test/identity-access-contracts` | Claude defines independent contracts for phases 3–8, including negative, concurrent and interrupted paths. Keep CI passing. Record pending cases explicitly and introduce necessarily failing executable cases first in their owning phase. No production changes or skipped checks. |
| 3 · `feat/identity-foundation` | Identity and sign-in. Verify additive migration and bootstrap, issuer and audience rejection, expiry, unlinked and inactive denials, authorized link migration, test adapter substitution in Go and React and unchanged business logic. |
| 4 · `feat/application-rbac` | Policy and legacy transition. Prove multi-role union, custom edits and retirement, default denial, concurrent last-admin protection, live revocation, stale sessions after reactivation, migration matrix and elevated checks on every reference path. Revalidate authorization before each protected source-check stream event (IAM-4-R01). Verify ingestion behavior and audit. |
| 5 · `feat/iam-administration-api` | Employee, invitation, identity, role and effective-access operations. Verify generated contracts, denied delegation, idempotent retries, deactivation, audit history and redaction. Keep pending external effects visible. Isolate IAM writes from ordinary authorization and bind provider revocation to the deactivation operation (IAM-5-S04 and IAM-5-D05). |
| 6 · `feat/database-access-management` | Under the [OD-01](open-decisions.md) exception approved in ADR 0028, verify that only the isolated IAM worker processes the dedicated IAM queue and that ETL workers retain their existing queue policy and lack provisioning privileges. Verify one-use employee credential setup before direct login and administrator-initiated resets. Reconcile pending provider revocations with bounded, audited retries that protect sessions created after reactivation. Reconcile external delivery to superseded invitation recipients (IAM-6-R06). Exercise real PostGIS privileges, collisions, identifier rejection, group changes, termination, worker interruption, forged or duplicate dispatch, replayed setup, privilege drift, stale retries and reconciliation. Replace the local ETL worker initialization credential, recheck API and worker isolation (IAM-6-Q07) and preserve QGIS grants. |
| 7 · `feat/iam-administration-ui` | Users, Roles & Permissions, Database Access and Audit Log. Verify repeated caller headers across generated clients (IAM-7-F03). Verify protected navigation, deep links, controls, stale sessions, failure recovery and routine onboarding and offboarding without SQL using Vitest and Testing Library. |
| 8 · `chore/iam-release-readiness` | Isolated end-to-end rehearsal from bootstrap through invitation, sign-in, custom roles, database setup, QGIS, reset, revocation and offboarding. Verify audit completeness, adapter replacement, migration, rollback, ingestion and publication. Deliver operator and recovery instructions with evidence and outstanding release restrictions. |

Use Go tests and Testcontainers for server behavior and actual transaction,
catalog and session assertions. Regenerate affected OpenAPI clients at each
contract change. Keep incomplete phase combinations out of production.
