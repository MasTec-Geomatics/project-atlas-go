# IAM acceptance contracts

**Phases 3–6 have local fixture evidence.** Phases 7–8 and full cross-cutting evidence remain pending. This file defines independent acceptance contracts for phases 3–8 of
the [IAM roadmap](iam-roadmap.md) and [ADR 0028](adr/0028-centralized-identity-and-access-management.md).
The project owner approved the design in [PR #37](https://github.com/MasTec-Geomatics/project-atlas-go/pull/37) on 2026-12-16.

`tests/acceptance/iam.sh` checks the published OpenAPI contract offline. It covers the protected reference surface, the two
public exceptions, bearer credentials with no anonymous alternative, and
distinct 401, 403 and 503 responses. It does not prove runtime behavior.

## Conventions

- **IDs.** `IAM-<phase>-<area><nn>`. IDs are stable. Never renumber or reuse
  one. Retire an ID by marking it withdrawn with a reason.
- **Test-first.** The owning phase PR adds each executable case before the code
  and shows it failing where practical. No skips, and no weakening to pass.
- **Harnesses.**
  - **GT:** Go test with Testcontainers PostgreSQL/PostGIS. Use it for
    transactions, locks, catalogs, sessions and River.
  - **GH:** Go `httptest` with the real router and a deterministic test
    adapter.
  - **BA:** Bash acceptance, offline, against `contracts/` and generated
    artifacts.
  - **VT:** Vitest and Testing Library.
  - **E2E:** the isolated rehearsal (phase 8) with real PostGIS, a real
    `psql` or QGIS-equivalent client and the test adapter.
- **Evidence.** Pass means the stated observable result. It never means a log
  line or source text. Also assert that nothing else changed (no extra rows,
  grants or sessions).
- **Redaction oracle.** A planted canary secret (token, password, invitation
  URL, verifier) must appear in no audit row, log, trace, error body, job
  record or queue payload. Call this "canary absent" below.

Count audit rows per logical decision and outcome. Check related operations,
provider results and database triggers separately. Duplicate delivery must
never create a second successful grant. For account status tests, distinguish
a valid session for an inactive employee (403) from a session invalidated by
the authentication cutoff (401).

## 1. Cross-cutting invariants (checked in every phase)

| ID | Pending scenario | Harness |
| --- | --- | --- |
| IAM-X-01 | Every operation in the published contract other than the two public exceptions answers 401 with no valid credential, 403 when the caller lacks the permission, and 503 when verification or policy is unavailable. The three statuses differ from each other. The only body checks are the redaction oracle and that no raw provider or SQL payload appears. No other body content is required. | GH |
| IAM-X-02 | After each contract change, regenerated Go and Orval clients leave no diff, and `iam.sh` still passes. | BA |
| IAM-X-03 | Health and static geography stay anonymous and contain no administrative content. | GH |
| IAM-X-04 | The old reference behavior is unchanged for any employee whose effective permissions include the permission for that action, such as seeded Maintainer or Admin. Statuses, payloads and NDJSON framing are the same. The same request from an employee without that permission is 403. In Phase 3 the legacy grant decides. | GH |

## 2. Phase 3: identity and sign-in

The [Phase 3 guide](identity-foundation.md) describes operator prerequisites. Evidence below uses local fixtures. Actual Clerk issuance, authenticated production access and deployment remain unverified.

| Cases | Executable evidence |
| --- | --- |
| A01–A05, A08, S03 | [Signed token, expiry, key rotation and production rejection tests](../api/internal/identity/clerk_session_test.go) and [Clerk claims](../api/internal/identity/clerk_test.go) |
| A06–A07, B03, S01 | [Router and database checks](../api/internal/httpapi/identity_test.go), [catalog compatibility](../api/internal/httpapi/catalog_test.go) and [offline bootstrap exclusion](../tests/acceptance/identity-foundation.sh) |
| M01–M02 | [Snapshot restore and forward migration](../api/internal/migrations/identity_test.go) |
| B01–B04, L01–L04 | [Provisioning transactions](../api/internal/provision/provision_test.go) and [host command through API authorization](../api/cmd/atlas-identity/command_test.go) |
| S01–S03 | [Browser sessions](../web/src/auth/AdminSession.test.tsx) and [credential scope](../web/src/api/fetcher.test.ts) |

Fixture: two issuers (only A trusted unless specified), test adapter signing keys, one
active linked employee, one unlinked subject, one inactive employee, and the
legacy role table populated.

| ID | Action | Pass evidence |
| --- | --- | --- |
| IAM-3-A01 | Bearer token with a wrong issuer. | 401, no employee lookup side effects. |
| IAM-3-A02 | Right issuer, audience missing. Repeat with a wrong audience and with a valid authorized-party origin. | 401 each time. An origin match never substitutes for audience. |
| IAM-3-A03 | Expired token, a token with no expiry, `nbf` in the future, a disallowed algorithm (including `none`), a wrong token type and an empty subject. | 401 each. |
| IAM-3-A04 | Token signed by an untrusted key. Rotate keys inside and outside the bounded window. | Untrusted is 401. Keys inside the window are accepted, and keys outside it are 401. |
| IAM-3-A05 | The verifier has no valid cached key for the token and cannot reach its key source. Repeat with a cached key still inside the bounded window. | 503 when no valid cached key exists, never 401 or 200. A key still inside the window verifies normally. No key past the window is ever accepted. |
| IAM-3-A06 | Valid token, no link. Then valid token, linked inactive employee. | 403 for both. Provider-supplied roles or claims never grant access. |
| IAM-3-A07 | The same subject string S arrives in valid tokens from issuer A and from issuer B. Both issuers are configured as trusted. Only A has a link. | The token from A is authorized. The token from B is 403 as a valid but unlinked subject. Identical subject strings never cross issuers. |
| IAM-3-A08 | Session id or authorized party missing or mismatched (Clerk adapter rules). | 401. |
| IAM-3-M01 | Apply the Phase 3 migration to a database that holds the legacy rows. | Additive only. Legacy rows and applied migration files are byte-identical. Existing permissions behave as before behind active-identity checks. |
| IAM-3-M02 | Apply the Phase 3 migration forward twice. Then restore the protected pre-migration backup and apply forward again. Use an empty database and a populated one. | The migration is forward-only, and no down step is used. The second apply is a no-op. After restore the baseline matches the pre-migration state. Re-applying gives the same result as the first apply, with no data loss. |
| IAM-3-B01 | Run bootstrap with owner authorization and a designated Clerk pair. | One employee, one link, one initial administrator grant and one audit row. Bootstrap is sealed. |
| IAM-3-B02 | Replay bootstrap. Also run two bootstraps concurrently. | Exactly one effect. The second is refused and audited. No admin is added or replaced. |
| IAM-3-B03 | First sign-in by an arbitrary new subject. Also probe the public API for any bootstrap route. | Denied, and nothing is created. No such route exists in the contract. |
| IAM-3-B04 | Bootstrap with no verified control of the designated pair, or with no designated employee while no administrator exists. | Refused, with no partial rows (single transaction). |
| IAM-3-L01 | Link migration: old link retired, new link tested, both retained. | Old pair preserved as retired history. Old pair no longer authorizes. A privileged link needs a second, independent administrator. |
| IAM-3-L02 | Link a pair already linked to another employee. | Refused. No silent reassignment. |
| IAM-3-L03 | Two legacy roles for one pair. | One link. Capabilities are unchanged. |
| IAM-3-L04 | Names or emails that match. | Never used to link. |
| IAM-3-S01 | Replace the verifier with the test adapter in Go. Replace the provider boundary in React. | The same business-logic tests pass unchanged. Provider roles or claims are never accepted as access. |
| IAM-3-S02 | Browser sends a token to a cross-origin URL. | Credentials are attached only to same-origin API calls (VT). |
| IAM-3-S03 | Use production configuration and present a credential that only the test adapter would accept. | The credential does not authenticate. The test adapter is unavailable in production. How that is achieved is not prescribed. |

## 3. Phase 4: application RBAC

The [implementation notes](application-rbac.md) describe the permission
matrix, lock order, cutover boundary and outstanding environment checks.

| Cases | Executable evidence |
| --- | --- |
| P01–P07, R04 | [Live role decisions](../api/internal/identity/permissions_test.go), [contract matrix](../tests/acceptance/rbac.sh) and [real router](../api/internal/httpapi/rbac_test.go) |
| R01–R03, I01 | [Revocation during requests and streams](../api/internal/httpapi/rbac_test.go), [queued load](../api/internal/httpapi/catalog_test.go), [browser denial](../web/src/auth/AdminSession.test.tsx) and the existing ingestion and publication integration suite |
| C01, U02–U03 | [Concurrent mutations and database audit](../api/internal/migrations/rbac_test.go) |
| C02–C03, R02, U01 | [Policy changes and replay](../api/internal/policy/policy_test.go) and [denial evidence](../api/internal/identity/permissions_test.go) |
| T01–T06 | [Host provisioning and comparison](../api/internal/provision/provision_test.go) and [legacy isolation](../api/internal/identity/permissions_test.go). Live ingress isolation and owner approval remain release gates. |

Fixture: Standard user, Maintainer, Admin seed roles plus custom roles, five
employees, legacy rows covering admin, maintainer, viewer, operator and
unmapped.

| ID | Action | Pass evidence |
| --- | --- | --- |
| IAM-4-P01 | Employee holds two roles with different permissions. | Effective permissions are the union. Removing one role leaves the other's. |
| IAM-4-P02 | Edit a custom role, then retire it. | Edit takes effect on the next request. A retired role contributes nothing, and keeps its history. |
| IAM-4-P03 | New capability is registered. | No existing role, including Admin, holds it. Request is 403 until granted. |
| IAM-4-P04 | Unknown permission names, wildcard grants and role-name checks. | Unknown is denied. Wildcards are rejected on write. A role renamed to "Admin" gains nothing. |
| IAM-4-P05 | Every protected reference operation, including every GET listing, load status, history, check result and the diagnostic stream. Static geography codes and health probes are excluded (see IAM-X-03). | Each is 403 for Standard user and for a role holding only unrelated permissions. Read-only reference access is still elevated. |
| IAM-4-P06 | Each separately gated action (submit, cancel, retry, inspect, check, import, edit, rollback, schedule, publish). | Granting one permission enables only that action (matrix test). |
| IAM-4-P07 | Policy lookup raises an error. | 503, with no cached allow. |
| IAM-4-R01 | During an open diagnostic or source-check stream, separately revoke a role, retire the identity pair through migration, advance the employee cutoff and interrupt authorization lookup. Include a still-authorized control. | Revalidate before every protected event. Stop before the next datum after revocation commits or verification fails. No publication names, states or progress reach the revoked recipient. The worker may finish independently. The authorized control continues. |
| IAM-4-R02 | Revoke while a write is in flight. | Local writes serialize with the revoke. Either the write committed before it, or it is denied. No third outcome. |
| IAM-4-R03 | A load already queued when its submitter is revoked. | The committed load continues under service authority with the original actor recorded. A new command by the revoked user is 403. The user's session never becomes service authority. |
| IAM-4-R04 | Deactivate, reactivate, then replay a token issued before deactivation, including after refresh. | 401 for any session authenticated before the durable cutoff. Fresh authentication after reactivation succeeds. If the adapter cannot prove session start, fail closed. |
| IAM-4-R05 | Unlink an employee while a session and an outstanding challenge exist. This is separate from deactivation and recovery. Use real PostgreSQL and the test adapter. | In the committing transaction, the challenge is expired and the durable cutoff advances. A token authenticated before the cutoff gets 401, including after refresh. The employee's other state is unchanged. One audit row is written. Canary absent. |
| IAM-4-R06 | Run recovery of a link, with old proof unavailable and a second administrator approving. Use the same checks as IAM-4-R05. | The same cutoff and challenge-expiry results as IAM-4-R05, with both actors audited. The retired pair is preserved and no longer authorizes. |
| IAM-4-R07 | After a verified relink, present three tokens: one authenticated before the cutoff, one refreshed from a pre-cutoff session, and one from fresh authentication after the relink. Run it for unlink and for recovery. Fail-closed handling when the adapter cannot prove session start is covered by IAM-4-R04. | The stale token and the refreshed pre-cutoff token get 401. The fresh authentication succeeds. The old pair stays denied. |
| IAM-4-C01 | Run controlled concurrent transactions in GT. Hold the first transaction at a test barrier after it acquires the common lock. Start the second, then release the first. Cover every pairing of role edit, retirement, unlink and deactivation that could remove the last full-authority administrator, in both orders. | In every ordering, at least one active, sign-in-capable administrator with an active link and the full administrative permission set remains. The second transaction waits on the common lock, rechecks, and is refused if it would remove the last one. Fixed orderings are used, with no repeat count. |
| IAM-4-C02 | A delegated editor tries a role containing permissions beyond their own, or one shared through a role they can edit. | Refused. Self-elevation, including through a shared role, is refused. A retried identical request is idempotent. |
| IAM-4-C03 | Submit a role edit with a stale version precondition. | A conflict result, with the status the published contract defines, and no change. |
| IAM-4-T01 | Run the migration matrix for every legacy assignment. Verified active admin. | Admin after review. |
| IAM-4-T02 | Maintainer. | Maintainer. |
| IAM-4-T03 | Viewer or operator. | No grants. Standard user only after general approval. Continued reference administration only by a separate explicit grant. |
| IAM-4-T04 | Unmapped, inactive, duplicate and disputed records. | Preserved, denied, queued for review. |
| IAM-4-T05 | Compare effective capabilities in both directions per employee and sign-in pair against the pre-transition snapshot. Include previously linked, newly linked and reactivated viewers. | Expansions and missing legitimate access are listed. Any unexplained expansion fails the comparison, and cutover is blocked until the owner resolves the exceptions. |
| IAM-4-T06 | Staged pair and old authorizer. | Decisions are compared, never combined. After cutover the old path is unreachable, including after a revocation. Legacy rows are read-only and disconnected. |
| IAM-4-I01 | Existing ingestion and publication runs with the new policy. | Worker payload and published data are unchanged. Load actor fields remain backward compatible. |
| IAM-4-U01 | Audit every grant, revoke and denial. | Each has actor, target, safe before and after, result, reason code and correlation ID. A failed attempt is audited after rollback. Canary absent. |
| IAM-4-U02 | Runtime role attempts update or delete on audit rows. | Denied at the database. |
| IAM-4-U03 | Direct database editing. In isolated GT fixtures, attempt as a runtime role and perform as a separately authorized database login direct edits to role, assignment, link, status and cutoff rows with SQL, bypassing the application. | Unauthorized edits fail. Each effective change writes an append-only audit row from the database. The row records the database login, a safe before and after, and a correlation ID where available. Audit tables are not audited recursively. Canary absent. |
| IAM-4-U04 | Reference-side effects. **Due with the Phase 6 managed path.** In GT, change a group membership, login attribute or grant in the reference cluster out of band. Then make one through the managed path. | Each change has an audit record. Managed and unmanaged changes are distinguishable. Raw SQL and provider payloads are absent. Canary absent. |
| IAM-4-S01 | Live resource scope, positive check. A caller holds the permission and is in scope for a resource. **Due with the feature that implements resource scope.** The scope model isn't defined in the approved documents. | The request succeeds. A scope change takes effect on the next request without a new token. |
| IAM-4-S02 | Live resource scope, denied checks. Cover a caller who holds the permission but is out of scope. Cover a caller who is in scope but lacks the permission. Cover a scope lookup error. **Due with the same feature as IAM-4-S01.** | 403 for the first two, with no resource data returned. 503 for the lookup error, with no cached allow. Admin gets no exception. |
| IAM-4-W01 | Work in progress, positive and denied. An authorized caller reads WIP. An unauthorized caller, including a Standard user, is denied. Revoke during an open stream. **Due with the WIP feature.** | The authorized read succeeds. The unauthorized read is 403, with no WIP data or existence leak. The stream stops before the next protected datum. |
| IAM-4-A01 | Release approvals. A publication or deliverable lacking approval is attempted by Admin. By a user with the publish permission. By a requester without approval authority attempting to approve their own work. Then run a valid approved publication. **Due with the approval workflow feature.** | The first three are refused. Admin has no bypass. The approved publication succeeds. Each outcome has one audit row. |

## 4. Phase 5: IAM administration API

The [administration API](iam-administration.md) uses the generated server and
client, an Admin, a delegated administrator with a subset, and a Standard user.
Live tenant delivery and session termination remain release checks.

| Cases | Executable evidence |
| --- | --- |
| G01, X01–X02 | [Contract checks](../tests/acceptance/iam.sh), [route policy](../tests/acceptance/rbac.sh), [HTTP failures](../api/internal/httpapi/iam_test.go) and [Orval requests](../web/src/api/iam.test.ts) |
| D01–D05, E01, L01–L03 | [Generated client through the real router](../api/internal/httpapi/iam_lifecycle_test.go), [policy transactions](../api/internal/policy/policy_test.go) and [read projections](../api/internal/iamread/read_test.go) |
| I01–I03, V01–V05, S01–S04, U01–U02 and Phase 4 R05–R06 | [Employee lifecycle and cutoff tests](../api/internal/lifecycle/lifecycle_test.go), [Clerk loopback tests](../api/internal/clerkadmin/provider_test.go) and the read and router fixtures above |
| Phase 4 R07 (partial) | The lifecycle fixture checks stale, refreshed and fresh authentication on the retained identity. Authentication with the replacement after recovery and a full unlink and relink remain unverified. |

| ID | Action | Pass evidence |
| --- | --- | --- |
| IAM-5-G01 | Contract and generated-code check. | Every new operation requires bearer credentials and declares 401, 403 and 503. Regenerated Go and TypeScript clients match. |
| IAM-5-D01 | Delegated administrator grants a permission they lack, or creates an assignment for themselves. | 403, with a denial audit row. |
| IAM-5-D02 | Admin approves their own privileged link, or resets another administrator's credentials unilaterally. | Refused. |
| IAM-5-D03 | Database administration permission used to edit a role or identity link. | 403. |
| IAM-5-D04 | Before exposing revoke operations through the administrative API, read an assignment, revoke it, then reassign the same role to the same employee without changing the role version. Submit the stale revoke, then a current one. | Verify the assignment instance atomically at revocation. Employee, role and role version alone are insufficient. Reject the stale request and preserve the replacement assignment. A currently authorized revoke targeting the replacement succeeds. |
| IAM-5-D05 | Connect with distinct ordinary and IAM logins. Exercise the generated client and attempt direct writes with the ordinary credential. | Authorization and denial recording work. PostgreSQL denies employee, identity and assignment changes, direct success audit inserts and assumption of the IAM role with SQLSTATE 42501. IAM operations succeed under the restricted writer. |
| IAM-5-I01 | Repeat an identical request with the same idempotency key. | Same outcome, one effect, one operation ID. |
| IAM-5-I02 | Reuse the key with different parameters. | Conflict. Original is unchanged. |
| IAM-5-I03 | Two concurrent identical requests. | One effect. Both receive the same outcome. |
| IAM-5-V01 | Invite an employee. | Employee is pending, with no access. Enrollment is single-use, time-limited and bound to employee and provider. Invitation URL is never stored or returned in logs. |
| IAM-5-V02 | Accept the invitation with a matching email but a different subject, with a replayed or expired enrollment, or by an unknown user. | Refused, nothing activates. Collisions are refused. |
| IAM-5-V03 | Activation without fresh authentication, or without explicit confirmation. | Refused. Acceptance alone grants nothing. |
| IAM-5-V04 | Provider times out during invitation. | Operation is visibly pending or ambiguous. A retry reads provider state first. Never a blind resend. |
| IAM-5-V05 | Invitation adapter lacks an operation. | Explicit "unsupported" result, not a silent success. |
| IAM-5-S01 | Deactivate an employee. | In the committing transaction: sessions blocked, assignments removed, challenges expired, cutoff advanced. Managed database suspension stays pending until verified. With no managed account history, record and expose `not_applicable` in the same transaction. Provider revocation remains independent. |
| IAM-5-S02 | Reactivate. | Starts with no access until fresh decisions and fresh authentication. |
| IAM-5-S03 | Provider session revocation unsupported or failed. | Local denial is still immediate. Shown as pending external effect. |
| IAM-5-S04 | Edit contact details between deactivation commit and provider dispatch. Then exercise a delayed operation after reactivation and after a later deactivation. | The edit preserves the pending revocation. Only the current deactivation can revoke sessions. Reactivation cannot overlap an in-flight attempt. |
| IAM-5-E01 | Effective-access read. | Lists the union with each contributing role. Matches the live authorizer. |
| IAM-5-U01 | Audit reads. | Allowed for audit permission only. Allowlisted fields. Canary absent in every response, including errors. |
| IAM-5-U02 | Audit history for each operation above. | A successful change and its audit row commit together. A failure is recorded after rollback. |
| IAM-5-L01 | Successful lifecycle, part 1. As Admin through the generated client and test adapter, create a pending employee and start an invitation. The invited person then completes provider proof with fresh authentication. An authorized administrator explicitly confirms activation. | Every step succeeds. Before confirmation the employee has no access. After confirmation the employee is active and linked by exact issuer and subject, and can authenticate. Each step wrote exactly one audit row in its committing transaction. Canary absent. |
| IAM-5-L02 | Successful lifecycle, part 2. Create a custom role from registered permissions. Edit it with the current version. Assign it and a seed role to the employee. Read effective access. Then deactivate the employee. | Create, edit and assign succeed. Effective access lists the union with each contributing role and matches live requests. The edit applies on the next request. Deactivation blocks sessions, removes assignments, expires challenges and advances the cutoff in one transaction. The old token then gets 401. With no managed account history, database suspension is `not_applicable` and has its own service audit event. A managed account instead remains pending until verified suspension. Each command writes exactly one decision audit row. Apart from the specified service event, nothing else changes. |
| IAM-5-L03 | Create a privileged link, approved by a second, independent administrator. | The link is created and audited with both actors. The requester cannot approve their own link (see IAM-5-D02). |

## 5. Phase 6: database access management

Local evidence is divided among `TestDatabaseAccess` (intent and recovery),
`TestIAMRecovery` (lost Atlas commits, revoked authority and divergent restores),
`TestDatabaseTarget` (PostgreSQL privileges, sessions and SCRAM),
`TestIAMQueue` (River isolation and forged dispatch), `TestIAMAdministration`
(HTTP permissions), `TestHandoff` (mutual TLS) and `TestEmployeeLifecycle`
(provider recovery). See the [worker guide](iam-database.md) for environment
controls. The disposable Atlas snapshot test invalidates outstanding setup
and dispatches only suspensions. The independent reference restore test
checks that a replaced database identity cannot reopen a login.
Combined environment restore rehearsal, continuous external audit collection,
a live tenant and a real QGIS workstation remain release checks.

Fixture: PostGIS cluster with `reference_reader`, `reference_maintainer`,
existing grants and QGIS styles. Dedicated IAM worker and ETL worker with
separate roles and pools.

| ID | Action | Pass evidence |
| --- | --- | --- |
| IAM-6-Q01 | Enqueue an IAM job and an ETL job. | Only the IAM worker takes the IAM queue. ETL worker policy and behavior are unchanged. |
| IAM-6-Q02 | ETL worker role and ordinary API role attempt to create roles, signal sessions, call the privileged routines, assume the executor identity or edit the allowlist. | All denied by PostgreSQL. |
| IAM-6-Q03 | A queue writer inserts a forged job whose operation ID Atlas never created. | The worker reloads from atlas and finds no matching intent. No cluster change is made. The attempt is audited. |
| IAM-6-Q04 | Job payload content. | Contains the versioned operation ID only. No secret, SQL or role attributes. |
| IAM-6-H01 | Review the executor and routine owners. | No superuser. Owners are non-login with restricted SET and inheritance. PUBLIC has no execute on routines. Search paths are pinned. Untrusted schema cannot shadow a routine. Provisioning is blocked when this does not hold. |
| IAM-6-H02 | Routine inputs of hostile names, `;`, quotes, over-length, non-ASCII, reserved and a group name outside the two pinned groups. | Rejected. No SQL, arbitrary role, attribute or grant option is accepted. |
| IAM-6-H03 | Connect as the executor identity and attempt direct role creation or alteration, `pg_terminate_backend`, grants, reads of operational data and allowlist edits. Then check each routine owner. | All direct attempts are denied by PostgreSQL. Only the fixed routines succeed. The role-management owner cannot signal sessions. The signaling owner cannot manage roles. Neither is superuser, and each is non-login. |
| IAM-6-N01 | Create a login for an employee. | Generated ASCII name within the length limit, registered with its OID. NOLOGIN and no usable password. |
| IAM-6-N02 | Pre-existing role with the generated name. | Never adopted automatically. Needs reviewed ownership evidence. Ambiguous bindings are quarantined, and an unrelated role is untouched. |
| IAM-6-N03 | Drop and recreate a role with the same name (OID changes). | Detected before the next operation, and the operation is refused. |
| IAM-6-N04 | Two operations on one account. Hold the first at a test barrier and start the second. | The second does not proceed until the first completes. Final state reflects the first and second in that order, with no interleaving. |
| IAM-6-C01 | Setup with fresh employee authentication, one-use authorization. | Direct login is enabled only after the employee-selected secret replaces the setup state. No temporary QGIS password exists. Exercise [pre-mutation refusal](iam-target.md#setup-blocked-by-a-starting-session) as well. Verify no target change, no replay of the refused submission and at most one successful redemption before the original expiry. |
| IAM-6-C02 | Replay a redeemed setup. Also try one from a superseded generation, an expired one, one for another employee, and one without fresh authentication. Run each against an already active login and against a disabled one. | All are refused. Replay never disables an already active login and never enables a disabled one. Login state, credentials and memberships are the same as before the attempt. |
| IAM-6-C03 | Verify the secret path. | SCRAM over TLS only. Canary absent from PostgreSQL statement and error logs, queue rows, audit and traces. |
| IAM-6-C04 | Interrupt the worker mid-setup. | Outcome is uncertain, so fresh setup is required. No half-enabled login. |
| IAM-6-C05 | A stale retry of an old generation arrives after a newer one applied. | Fenced at the executor. Newer state wins. |
| IAM-6-C06 | An administrator initiates a reset for an employee with an open session. The employee redeems the new setup. | NOLOGIN commits first, old credentials stop working and sessions terminate. Direct login is enabled only after the employee-selected secret replaces the setup state. The employee updates saved QGIS credentials. Canary absent. |
| IAM-6-C07 | An employee rotates their own credential for an already approved account, with fresh authentication. Repeat for an employee with no approved account. | The approved rotation succeeds. Group membership and attributes are unchanged. The unapproved request is refused, with no account created. |
| IAM-6-C08 | After unlink or recovery, replay a setup authorization that was outstanding at that time. Run it against an active login and against a disabled one. Use the Phase 5 unlink and recovery operations against Phase 6 setup authorizations. | Refused, because the setup authorization is expired or its generation is superseded. Login state, credentials and memberships are unchanged. Replay never enables a disabled login. Canary absent. |
| IAM-6-G01 | Assign Reader, then change to Maintainer, then none. | One approved group at a time. Membership matches in `pg_auth_members`. Inherited privileges are shown, including reader through maintainer where configured. |
| IAM-6-G02 | Role has an unexpected membership, ownership, direct grant, unsafe PUBLIC access or admin attribute. | Grant and re-enable are blocked. |
| IAM-6-G03 | Employee login's attributes. | No createrole, createdb, replication, bypassrls, object ownership or grant option. No access to operational data or private staging objects. |
| IAM-6-G04 | Edit an application role. | SQL access is unchanged. |
| IAM-6-G05 | Self-provisioning, self-upgrade, and a provisioning authority that gains personal membership. | Refused. Credential rotation for an already approved own account is allowed. |
| IAM-6-G06 | Interrupt the worker before, during and after the cluster change of a group assignment. Then recover. | Recovery reads the receipt and catalog first, with no blind retry. The login ends in exactly the approved group or exactly the prior state, never both groups. Actual, desired and unknown state are reported separately. |
| IAM-6-T01 | Disable, reset, remove or downgrade with an open QGIS session. | NOLOGIN commits first, then old credentials are invalidated, memberships revoked, and sessions terminated across databases. Loop until none remain. |
| IAM-6-T02 | A connection races the disablement. | Rechecked and terminated. Nothing remains. |
| IAM-6-T03 | Termination or identity cannot be verified. | Offboarding stays incomplete, with an immediate alert. Nothing is reported as complete. |
| IAM-6-T04 | Offboarded account. | Never re-enabled automatically. A requested re-enable verifies actual access first. |
| IAM-6-T05 | Initiator loses rights after queueing a revocation. | The revocation still runs, and runs ahead of other work. Grants recheck employee and initiating authority first. |
| IAM-6-T06 | Request re-enable of an offboarded account. Run once with drift present (an extra membership) and once with a clean account. | With drift it is denied and nothing is enabled. With a clean account it is allowed only after the explicit request, verified actual access and a recheck of the initiator's authority. No re-enable happens automatically. |
| IAM-6-R01 | Reference database unavailable. | Intent stays durable. Access is reported as "unknown", not revoked. Alert and an escalation path are visible. |
| IAM-6-R02 | Interrupt dispatch between commit and enqueue. Rescan. Let the queue deliver more than once. | The intent is enqueued at least once. Any number of deliveries gives exactly one cluster effect and one receipt, deduplicated by operation ID. |
| IAM-6-R03 | Timeout after the cluster change applied. | Retry reads the receipt and catalog before acting. Applied generation and receipt match. |
| IAM-6-R04 | Drift introduced out of band (extra group or grant). | Reconciliation reports actual, desired and unknown state separately. A positively identified managed login is contained despite drift. |
| IAM-6-R05 | Restore an older snapshot of both databases. | Revocations replay first. Stale setup requests are invalidated. Bindings are revalidated. No privilege returns from the snapshot. |
| IAM-6-R06 | Correct an employee's address after invitation dispatch starts. Reconcile delivery to the superseded recipient, including a timeout. | Check provider state, invalidate the external invitation where supported and audit the outcome. Surface unresolved delivery without resending or reviving the expired Atlas challenge. |
| IAM-6-Q05 | QGIS regression, using a QGIS-equivalent client. | An approved login using verify-full TLS reads the reference layers and styles. Existing and future object grants, restricted views and loader ownership are unchanged. verify-full is enforced by the client, so a client configured for verify-full refuses a server with a wrong host name or an untrusted certificate. The server cannot force that mode. |
| IAM-6-Q06 | The queue delivers a duplicate of a legitimate job, with the same operation ID, once or several times. | The cluster change and its receipt are applied once. Later deliveries find the recorded outcome and change nothing. |
| IAM-6-Q07 | Inspect effective local Compose credentials and exercise the API and ETL worker logins separately against PostgreSQL. Attempt direct changes to employee links, bootstrap seal and IAM audit history, including through role assumption. | Distinct least-privilege logins retain required application and ETL access. Neither service receives initialization, migration, host provisioning or IAM executor credentials. PostgreSQL denies unauthorized writes, audit tampering and escalation. |

## 6. Phase 7: IAM administration UI

Fixture: Vitest and Testing Library, generated Orval client mocked at the
network boundary with the generated types, never hand-written types.

| ID | Action | Pass evidence |
| --- | --- | --- |
| IAM-7-N01 | Render navigation and menus for Standard user, Maintainer, Admin and a custom role. | Users, Roles & Permissions, Database Access and Audit Log appear only with their permission. |
| IAM-7-N02 | Deep link to each page without the permission, signed out, or with an unlinked user. | No protected content renders. Sign-in or a denied page appears, and the API is not called for forbidden data. |
| IAM-7-S01 | Permissions change or session ends while a page is open. | Effective permissions refresh on navigation and session change. Controls disappear, stale data is cleared and polling and subscriptions stop. |
| IAM-7-S02 | The API returns 403 on an action the UI allowed. | UI trusts the server, shows a denial and does not retain the result. |
| IAM-7-F01 | The API returns 503, a network failure, or a stale-version conflict. | The error is shown with retry. A stale edit is surfaced for reload without silently overwriting. |
| IAM-7-F02 | Double click or retry on a mutating action. | One request per operation key. Pending external effects and ambiguous invitations are visible. |
| IAM-7-F03 | Send repeated caller headers through generated clients, including two Accept tuples on IAM commands. | Preserve all values according to HTTP header semantics and keep the explicit idempotency key authoritative. |
| IAM-7-U01 | Last administrator removal and self-elevation attempts. | Controls are blocked or the server refusal is shown. |
| IAM-7-W01 | Onboard via UI, with the test adapter: create employee, invite, assign roles, request database access, then offboard. | Every step completes with no SQL. Final screen shows offboarding as incomplete until verified. |
| IAM-7-R01 | Database Access, setup and reset screens, including the employee entering a chosen secret. | If the employee's secret is submitted, it goes once, to the authorized same-origin credential operation over the protected channel. That submission is necessary and is not a leak. After submission the canary is absent from the DOM, web storage, URL, history, query cache, console and every other request. No administrator screen ever displays or stores a password, setup authorization or invitation URL. |

## 7. Phase 8: release readiness (E2E rehearsal)

| ID | Action | Pass evidence |
| --- | --- | --- |
| IAM-8-E01 | One isolated run: bootstrap, invite, sign-in, custom roles, database setup, QGIS read, reset, revocation, offboarding. | Every step matches its owning-phase evidence. QGIS access ends after revocation. |
| IAM-8-E02 | Audit completeness for the whole run, including denials and failures. | Each step has exactly the expected audit rows. No gaps. Canary absent everywhere. |
| IAM-8-E03 | Replace the identity adapter with the test adapter and back. | No change to business logic or policy results. |
| IAM-8-M01 | Migrate a populated copy of legacy data. Verify the Phase 4 matrix and the recovery administrator. | Passes IAM-4-T01..T06. Real sign-in works for two administrators. |
| IAM-8-M02 | Roll back before the switch. | Baseline is unchanged. |
| IAM-8-M03 | After the switch, roll back to a pair lacking current identity or revocation semantics. | Refused, and protected traffic closes. Fix-forward is the only route. |
| IAM-8-M04 | Restore and reconcile (see IAM-6-R05), then the lockout recovery. | Audited, owner-controlled and never reopens auto-enrollment. |
| IAM-8-M05 | Restore an older atlas snapshot while retaining newer reference events with employee IDs missing from the snapshot. Exercise a stale sequence and incomplete allocation evidence, then rehearse [safe recovery](identity-foundation.md#employee-ids-after-restore) in isolation. | Provisioning stays stopped until the owner verifies original attribution, permanent reservation of missing IDs and a fresh allocation above all IDs ever issued or reserved. An unknown upper bound, ambiguous mapping or possible reuse blocks resumption. Record proof and sign-off before reopening. |
| IAM-8-I01 | Ingestion and publication during and after the rehearsal. | Unchanged outputs. In-flight loads finish under service authority, with the original actor. |
| IAM-8-D01 | Runbook review. | Operator and recovery instructions exist with evidence and listed release restrictions. |

## 8. Trust boundaries

Token and provider claims, the browser, the queue writer, the IAM worker, the
ETL worker, the ordinary API role, the reference cluster and the provider are
each untrusted by the others. Phases 3–6 cases above are the evidence, and each
must assert the negative result through that boundary, not through a mock of it.

## 9. Test boundaries and open questions

### Commitments the tests assert

These come from ADR 0028 and the roadmap, so the tests assert them directly.

- A revoked user's already committed queued load keeps running under service authority with the original actor. A new command by that user is denied. The session never becomes service authority.
- Adapters that cannot prove session start or fresh authentication fail closed.
- Statuses are 401 for invalid authentication, 403 for denied permission, and 503 for unavailable verification or policy. They are distinct. The tests assert nothing about other statuses or about 401, 403 and 503 body content beyond the redaction oracle (see IAM-X-01).
- Stale writes return a conflict. The exact HTTP status is whatever the published contract defines.
- The last-administrator guarantee holds across concurrent edits, retirements and unlinks.
- The tests do not assume that the server can force clients to use verify-full. Only the client enforces it.
- Migrations are forward-only. Recovery before the switch means abandoning the candidate. After the switch it means rollback to a pair with the current semantics, or fix-forward.

### Parameters for the owning phases

Use documented fixture values for timing and provider behavior. Keep production
settings and access decisions separate from test fixtures.

- Specify permission identifiers, key rotation windows, setup lifetime and fresh authentication age.
- Specify safe denial evidence for unauthenticated requests and the error payloads for 401, 403 and 503.
- Document session-start proof for each adapter, provider revocation timing and database availability assumptions.
- Identify where the verifier is derived and how the credential path enforces TLS. Keep the redaction checks in force.
- Record the barriers and orderings exercised by IAM-4-C01 and IAM-6-N04. These cases cannot prove every possible interleaving.
