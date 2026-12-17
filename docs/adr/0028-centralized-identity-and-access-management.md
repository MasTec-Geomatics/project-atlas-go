# 0028 — Centralized Identity and Access Management

- **Status** — Accepted for implementation by the project owner on 2026-12-16 in [PR #37](https://github.com/MasTec-Geomatics/project-atlas-go/pull/37).
- **Date** — 2026-12-16 (recorded)
- **Scope** — Amend the identity and role relations in [0016](0016-identity-provider-and-application-authorization.md), supersede the unresolved delegated login management requirement in [0019](0019-read-only-reference-database-access.md) and replace the open role hierarchy in [0026](0026-reference-administration-security-and-configuration-auditing.md). Their other controls remain in force.

## Context

This section records the pre-Phase 3 baseline. See the [identity foundation](../identity-foundation.md) for current behavior.

The [Go authorizer](../../api/internal/identity/permissions.go) depends on a concrete Clerk verifier.
It translates each action into fixed role names and [queries](../../api/internal/identity/queries.sql)
the [legacy table](../../api/internal/migrations/atlas/00002_reference_roles.sql)
by issuer and subject. Viewers can read the catalog, loads and checks. Operators
can also operate loads and run checks. Maintainers can edit and inspect sources.
Admin passes all defined checks. The [browser session](../../web/src/auth/AdminSession.tsx)
uses Clerk directly. The [verifier](../../api/internal/identity/clerk.go) checks
the authorized browser origin, but lacks an explicit API audience check.
There is no common employee status or configurable permission graph.
[Source writes](../../api/internal/httpapi/source_mutations.go) and
[load submissions](../../api/internal/httpapi/loads.go) pass only the external subject.

Original Python ADRs 0012, 0019 and 0022 at `d3d4764` describe replaceable
sign-in, individual QGIS access and portal login management. Preserve those
goals. The reviewed Python routes provide no enforced IAM baseline. A role
column, subject alone and a portal flag for password change cannot provide
multiple roles, issuer isolation or enforcement on direct connections.

## Decision drivers and considered options

Keep application policy under Atlas control, maintain attribution across
provider changes and separate direct SQL access from application access.
Provider claims couple policy to tenant configuration and can outlive revocation.
A fixed hierarchy requires releases for routine changes. Giving the HTTP pool
CREATEROLE or mapping app roles to PostgreSQL memberships expands the impact
of an application error. Shared logins lose attribution. Choose database
relationships, explicit grants and restricted provisioning operations.

## Decision

### Authentication and employee lifecycle

Clerk remains the only production adapter until a separately authorized corporate
Okta transition. In Go, a verifier accepts context and bearer credentials and
returns a verified issuer and subject with authentication freshness evidence.
Allow only configured issuers, algorithms, token types and trusted keys with
bounded rotation. Verify signature, validity interval, required expiry, exact
API audience, nonempty subject and provider session requirements. Retain Clerk
session ID and exact authorized-party origin checks. Configure and prove audience
issuance before switching. Reject missing audience even with a valid origin.
Keep SDK types, key configuration, token handling and provider errors inside
adapters. A separate invitation adapter reports unsupported operations explicitly.

React consumes session state, sign-in, sign-out and token acquisition through a
provider boundary. Install credentials only for same-origin API requests.
Keep provider secrets server-side in Doppler. A deterministic test adapter
must be unavailable in production. Exercise both boundaries without changing
business logic or accepting provider roles.

An authorized administrator creates a pending employee and initiates a supported
provider invitation. Bind a time-limited, single-use enrollment to the intended
employee and provider. Require verified provider proof of the intended account,
fresh authentication and explicit authorized confirmation before activation.
Invite acceptance alone grants nothing. Compare exact issuer and subject,
never email. Refuse collisions, replay, silent reassignment and unknown users.
For migration, verify control of the new identity, record approval, test the
new link, then retire the old link. Require independent administrator approval
for privileged links and recovery when old proof is unavailable. Preserve
retired pairs and history. No employee may approve their own privileges or
replace another administrator's credentials unilaterally.

Deactivation blocks all linked sessions locally in the committing transaction,
removes application assignments and requests separate database suspension and
revocation. Revoke provider sessions where supported. Reactivation requires
fresh access decisions and fresh authentication. On deactivation, unlink or
recovery, expire outstanding challenges and advance a durable authentication
cutoff. Reject sessions authenticated before that cutoff even after token
refresh or reactivation. Require reliable proof of session start or fresh
authentication from the adapter, failing closed if unavailable. Retain employee IDs permanently.

### Authorization

Resolve active link, active employee and the union of permissions from current
assignments to non-retired roles on every protected request. Deny unknown,
unmapped or missing capabilities, including for Admin. Fail closed on lookup
failure. Keep invalid authentication (401), denied permission (403) and
unavailable verification or policy (503) distinct. Enforce resource scope,
WIP and release approvals in addition to permissions.

| Seed role | Initial grants | Limits |
| --- | --- | --- |
| Standard user | General application use and own profile | No reference administration, IAM administration or database entitlement |
| Maintainer | General use, reference catalog and history reads, load control, checks, source management, inspection and reference administration | No IAM or database administration |
| Admin | All Maintainer grants plus application administration, employee and identity management, role and assignment management, database account management and audit review | No implied SQL login or approval bypass |

Seed ordinary editable roles with explicit permission edges. No role-name
checks, wildcard grants, automatic inheritance or automatic grants of new
capabilities. Administrators combine registered permissions into custom roles.
Treat even read-only reference administration as elevated. Protect layer and
source listings, load history and status, check results and diagnostic streams.
Check separate permissions for submissions, cancellation, retry, inspection,
checks, imports, edits, rollback, scheduling and publication controls. Keep
static geography codes and health probes free of administrative content.

Serialize policy, status and link changes on a common database lock acquired
before reading current authority. Recheck the actor and validate the resulting
graph before commit. At least one active, sign-in-capable employee with an
active link and the full administrative permission set must remain after
bootstrap, including across concurrent edits, retirements and unlinks.
Require full administrative authority for policy delegation and privileged
identity changes. Forbid delegating application permissions outside one's effective authority, indirect
self-elevation via shared roles and resetting credentials as impersonation.
Database provisioning authority neither requires nor confers personal SQL
membership. Prohibit self-provisioning and self-upgrades while allowing
credential rotation for an already approved account. Database administration
alone cannot edit policy or identity links.

Reauthorize before sensitive writes and before delivering further protected
stream data. Serialize local writes with revocation. For separate stores
define admission at the last authoritative check, preserve already committed
work and recheck new commands. Background service execution retains its own
bounded privileges and original actor. Never turn a revoked user's session into
service authority. On denial clear stale protected data and stop subscriptions.
Refresh effective permissions on session change, navigation and policy changes.
Guard routes, menus and actions independently of API enforcement.

### Administrative interfaces and evidence

Expose versioned OpenAPI operations with generated Go and Orval clients.
Users manages employee details, invitations, status, links and effective
permissions with contributing roles. Roles & Permissions manages role creation,
edits, retirement and assignment or revocation against a read-only capability
catalog. Database Access shows requested and observed access, inherited
privileges, drift, pending changes, resets and session termination. Audit Log
shows attributable changes and outcomes. Support employee self-service for
their own approved database credential only. Use version preconditions for
edits and return conflicts on stale writes.

Record actor employee ID, explicit service principal or unauthenticated denial, target, safe before
and after values, time, action, result, reason code and correlation ID.
Cover bootstrap, invitations, links, status, policy and membership changes,
credential lifecycle, reconciliation, denials and failed attempts. Commit
successful local changes with append-only database audit. Record failures
separately after rollback. Restrict audit reads and deny runtime update or
delete. Retain database auditing for direct edits and reference-side effects.
Use allowlisted fields across triggers, logs, traces, errors and job records.
Exclude authorization headers, tokens, invitation URLs, passwords, verifiers
and raw provider or SQL payloads. Avoid recursive auditing of audit tables.

### Delegated PostgreSQL administration

Keep direct QGIS access over verify-full TLS. Preserve the cluster groups
`reference_reader` and `reference_maintainer`, existing object and future
grants, restricted views, styles and loader ownership. One approved direct
group per managed login at a time, or none. Inspect inherited privileges
including reader access through maintainer where configured. Block grants and re-enablement on unexpected
memberships, ownership, direct grants, unsafe PUBLIC access or administrative
attributes. Verify no access to operational data or private staging objects.

Use a dedicated execution identity in an isolated worker process with a
separate secret and pool. Neither ordinary API nor ingestion worker can
administer roles, signal sessions, assume provisioning identities, edit the
allowlist or invoke privileged routines. The executor can call only fixed
[security-definer routines](https://www.postgresql.org/docs/18/sql-createfunction.html)
in a protected schema in reference for cluster changes. Revoke PUBLIC execute
in the creation transaction, pin trusted search paths with temporary schema
last, qualify objects and deny untrusted schema writes. Separate non-login
routine owners for [role management](https://www.postgresql.org/docs/18/sql-alterrole.html)
and [session signaling](https://www.postgresql.org/docs/18/functions-admin.html).
Constrain elevated privileges to those owners, including CREATEROLE with
ADMIN OPTION only where required and signaling rights only for termination.
No superuser. Review owner memberships and restrict SET and inheritance.
If hosting cannot support these boundaries, block provisioning.

Bind generated, length-limited ASCII login names to employee account IDs
and recorded PostgreSQL role OIDs in a protected target registry. Serialize
per account, verify name, OID, cluster and attributes before every operation.
Never adopt a collision automatically. Require reviewed ownership evidence
for existing accounts and revalidation after restore. Resolve group IDs only
to the two pinned groups. Validate and quote identifiers, parameterize values
where supported and expose no SQL, arbitrary role, attributes or grant options.
Employee roles cannot create roles or databases, replicate, bypass RLS, own
objects or delegate grants. Verify effective access across the cluster.

Create with NOLOGIN and no usable password. An administrator initiates setup
or reset. The employee authenticates freshly and redeems a short-lived
one-use setup authorization bound to account and generation in Atlas. Require
replacement with an employee-selected secret before enabling direct login.
No temporary QGIS password. [Password expiry](https://www.postgresql.org/docs/18/sql-createrole.html)
alone cannot enforce this. Use TLS and SCRAM, derive the verifier transiently
and deliver it only through the protected credential path to the executor.
Authenticate both ends of the encrypted handoff. Bind single-use redemption
to fresh employee proof, account and current generation. Check again before
applying and reject replay or superseded requests.
Prove redaction including database error and statement logs. Never persist
secret material in work queues. On interruption require fresh setup if outcome
is uncertain. Employees update saved QGIS credentials after rotation.

For reset, disable, removal or downgrade, commit NOLOGIN first, invalidate
old credentials as appropriate, revoke affected memberships and terminate
sessions for the verified login across databases. Recheck until no sessions
remain, including connections racing with disablement. Verify actual access
before any explicitly requested re-enable. No automatic re-enable after
offboarding. Contain a positively identified managed login even with privilege
drift. Quarantine ambiguous bindings without touching an unrelated role and
escalate immediately if identity or termination cannot be verified.
An application role edit alone never changes SQL access.

### Failure recovery

Commit desired state, audit and durable intent together in atlas. Use an
operation ID and scoped idempotency key bound to nonsecret request parameters.
Return the existing outcome on identical retries and reject conflicting reuse.
Under [ADR 0007](0007-independent-background-processing.md), use River for
execution ownership, timeouts and retries. Dispatch committed intents to a
dedicated IAM queue in reference using a versioned operation ID only. This
[OD-01](../open-decisions.md) exception separates IAM and ETL
queue consumers. Contention for shared PostgreSQL connections or I/O can
still delay IAM operations, including revocations.

Rescan unconfirmed dispatches after interruption and deduplicate by operation ID.
Never trust a queue writer as the authority for a change. The isolated worker
reloads the intent from atlas, checks its state and serializes per target.
Fence stale generations at the executor. Recheck desired state, employee and initiating authority
before granting. Revocations survive loss of the initiator's rights.

Record the applied generation and receipt with the reference-side change.
On timeout read receipts, catalogs and provider state before retry. Use
provider idempotency where available. Stop ambiguous invitations for review
instead of resending blindly. Retry transient errors with bounded backoff,
surface persistent failures for audited recovery and prioritize revocations.
Reconcile periodically and after interruption or restore. Report actual,
desired and unknown state separately. A disconnected database can retain
access until enforcement succeeds. Alert immediately, escalate for authorized
containment and keep offboarding incomplete until verified.

### Phase 6 implementation note

The [Atlas authorization boundary](../iam-control.md#independent-authorization)
applies the same rule to a stolen operation writer password as to a queue
writer. Separate API and worker approval logins attest individual live
transactions. Each service uses a fixed login pair and one extra connection
during approval. Owner-controlled records bind the admitted command to
its decision through retries and recovery. Neither manager attribution
nor service urgency proves authorization. The [upgrade procedure](../iam-control.md#upgrade-and-restoration)
applies the existing IAM rollback restrictions to these credentials and
guards. This note records implementation details without changing the
accepted decision or authorizing a rollout.

## Consequences and acceptance

The model preserves attribution and permits routine changes without SQL.
It adds a privileged execution boundary, live authorization reads and recovery
work across independent systems. No distributed atomicity is assumed.
The [migration and phase gates](../iam-roadmap.md) define acceptance, including
concurrent administrator protection, real PostgreSQL privilege checks, adapter
replacement, QGIS regression and rollback. The [logical schema](../atlas-db.dbml)
describes the implementation target. No phase authorizes production changes.
