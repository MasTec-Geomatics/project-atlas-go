# Database access control in Atlas

The API uses the IAM administration pool to read and request access.
The worker uses a separate Atlas login and pool for authorization, execution
records and reconciliation. Install `deploy/local/iam-control.sql` as the
Atlas owner after migrations and `atlas-grants.sql`. Neither connection
provides reference-side execution rights.

## Independent authorization

Assume a stolen administration or worker SQL password. The API verifies
the provider session, resolves the exact active link and checks current
Atlas permissions under the policy lock. Before the first privileged write
it obtains approval through a second PostgreSQL connection. The credential
worker independently verifies the employee session passed over mutual TLS.
Queue delivery supplies only an operation UUID.

| Process | Persistence login | Independent approval login | Approval scope |
| --- | --- | --- | --- |
| API | `atlas_iam` | `atlas_iam_authority` | Manager commands, policy, lifecycle, provider outcomes and audit |
| IAM worker | `atlas_iam_worker` | `atlas_iam_worker_authority` | Employee credential submission, processing a verified operation, provider outcomes and audit |

Both approval logins have Atlas CONNECT, schema USAGE and EXECUTE on
`approve_transaction`. They have no application table grants. A writer
cannot approve its own transaction. An owner-controlled trigger checks
the approval against the session login, transaction ID, backend PID,
scope and digest of a fresh transaction-local nonce. A session setting
by itself confers no authority. Tickets expire in 90 seconds, are replaced
on backend reuse within the same writer login and are discarded on crash recovery. The connection
used to issue each ticket closes immediately. Budget one extra connection
per simultaneous approval and use authenticated TLS and distinct Doppler
secrets. The 5-second approval timeout fails closed.

At admission an owner trigger records the command identity, actor and
link, employee, action, group, generation, urgency, desired state, hashes
and timestamps separately in `database_authorizations`. Processing status
and observations may change without changing that record. Current, retry
and predecessor reads reject missing or inconsistent evidence. Offboarding
binds to the pending effect for the approved employee deactivation.
Automated containment requires a verified predecessor with drift or an
uncertain credential outcome. Reconciliation requires a pending or failed
suspension. Both reference the predecessor operation. The isolated
Reference executor still checks bindings, generation and live privileges.

These controls protect against a stolen SQL login. The authenticated
application processes, database owners and privileged Reference routines
remain trusted. Compromise of a process with both secrets, a database
owner or the separate executor is outside this single-credential guarantee.
Isolate the affected service and rotate its secrets on compromise.
A writer retains its documented reads and can disrupt availability.

The ordinary `atlas_api` login has no direct IAM audit insert grant.
Its denial-only routines run with restricted owner rights. The guard
checks the session login, so these calls do not require an IAM writer
ticket. A compromised ordinary login can misattribute or flood denial
events. Treat them as reports of refusal, never as proof of employee
identity, authorization or successful execution.

### Upgrade and restoration

Migration 00018 switches the IAM write policy at commit. Follow
[ADR 0012](adr/0012-blue-green-deployment-strategy.md) and the approved
[IAM switch and recovery gates](iam-roadmap.md#migration-and-rollback).
Before the switch, rehearse on an isolated restore. Stage a compatible
rollback build of the prior API with the approval changes and its matching
frontend. Verify both slots and each worker against the migrated schema,
including denial auditing, deactivation and redelivery. An unmodified
pre-approval binary cannot perform IAM writes. Keep it off the rollback
route. Check both approval logins with a protected test transaction for
each service. Pool readiness alone does not check their passwords.

Drain old requests and workers, freeze writes and restrict client
connectivity before the switch. Until the switch, abandon a failed
candidate without changing the baseline. After commit retain the schema,
receipts and guards on traffic rollback. Route only to a verified pair
enforcing current semantics. If none is available, keep protected traffic
closed and fix forward. Never grant an older writer a trigger exemption.
These are release gates for Phase 8. No environment cutover is authorized.

Install the updated grants under isolation. Configure both
approval logins and verify the [local privilege checks](../deploy/local/test-grants.sh).
Do not reuse a login with role memberships, object ownership, replication
bypass or excess privileges, including SET or ALTER SYSTEM on
`session_replication_role`. The write guards fire even in replica mode
and reject IAM runtime writes outside origin mode. Apply the updated Reference routines too.
Old operation rows cannot establish authorization and receive no automatic
approval. Preserve them for investigation. Compare employee identities,
links, roles, deactivations and provider retry records against trusted
evidence before resuming services. Never replay unreviewed provider work.
Connect as the exact Atlas migration owner login. An assumed role does
not change the session identity. For each restored managed account call
`atlas_auth.hold_restored(employee, intent)` with the reviewed current UUID
under isolation. Include pending removals. The worker rejects unsealed
legacy requests, so verify the replacement suspension and its live
result before reopening connectivity. This appends a disable only. Follow the
[recovery procedure](#independent-database-recovery) and require new
authenticated grants. Never edit an authorization record to bless a restore.

## Account changes

A manager with `manage_database` requests changes for another employee.
Use the current account generation as a decimal string, omitting it
for creation. Include a nonblank idempotency key of up to 128 UTF-8 bytes.
Each actor has a separate key space. Retrying an identical administrative
request returns its original generation and latest recorded outcome.
Reusing that key with different parameters conflicts. After an uncertain
commit, retry with the same key and inspect the current generation.

| Action | Requested direct group | Effect |
| --- | --- | --- |
| create | Reader, Maintainer or none | Starts disabled for employee setup |
| assign | Reader, Maintainer or none | A downgrade or removal of membership requires fresh setup |
| reset | Omit | Retains the approved group and requires fresh setup |
| disable, remove | Omit | Suspends login and clears membership |
| reenable | Reader, Maintainer or none | Requires verified containment, then fresh setup |

Reader and Maintainer use the exact names `reference_reader` and
`reference_maintainer`. Omit the group for none. An account without a direct group remains
disabled. Assign a group to issue a new setup authorization. Creation, re-enablement
and upgrades require a currently linked active employee and rechecked
initiator authority. Deactivation queues an urgent suspension for a
managed account in the same transaction. Migration 00015 classifies
suspension as `not_applicable` under the account lock when there is no
managed account history. It corrects earlier pending and automatically
confirmed cases with no history and audits each correction. A missing
current intent with prior account history requires operator review. Reactivation never restores database access. An application
role change by itself leaves the login alone.

A setup authorization lasts 15 minutes from the request. Only the linked
employee can use the current operation ID and generation with authentication
less than five minutes old. Retirement of a link advances the employee
cutoff and invalidates outstanding authorizations. Rotation requires an
already enabled account. Both actions consume a generation before sending
the transient verifier. Replay is refused even with the same key. Update
saved QGIS credentials after success.

## Recovery

The worker scans committed operations for dispatch, prioritizing revocations.
It serializes work per employee, rechecks the latest generation and uses
the protected target receipt and catalog to reconcile interrupted changes.
Failed attempts become eligible for rescanning with exponential backoff from
five seconds up to five minutes. Completed changes are inspected every five
minutes. Once the next inspection is due, status reports unknown access and
clears the termination indicator until a fresh observation arrives, even if
the queue itself is offline. A re-enable request can still be queued using
the last successful termination receipt. The target checks the binding,
catalog and drain status again before acting. Login remains disabled until
fresh employee setup. Interrupted credential operations become eligible for inspection
after one minute and trigger containment. An administrator must explicitly
authorize a new setup after verified containment.

Treat `observed=unknown` as possible active access even when an earlier
operation was applied. Escalate unverified identity, termination, drift or
unreachable databases immediately to the authorized database operator.
Restrict connectivity while the outcome is unknown. Preserve operation IDs,
bindings and evidence. Review the target registry and catalog against the
approved employee and generation. Never adopt a name collision. Contain a
confirmed managed login, correct unexpected privileges and verify sessions
have drained before requesting re-enablement. After a denied grant, use
disable to establish a verified baseline before requesting another grant.

For restore, isolate clients and pause dispatch and credential handoff
before bringing either snapshot online. Verify employee allocation safety
and reconcile retained revocation history against both snapshots. Invalidate
old setups by superseding restored intents with disable operations for all
managed accounts before resuming workers. Keep connectivity restricted until
revocations, bindings, effective access and termination are verified in both
stores. An absent or ambiguous binding requires operator review. Enable new
setups only through explicit reviewed requests. End-to-end restore rehearsal
remains a Phase 8 release gate.

### Independent database recovery

Before restarting dispatch, reapply the restricted database ACLs including
revocation of PUBLIC access to Atlas. Compare every retained Reference
account and receipt with the permanent employee registry, including accounts
absent from the Atlas snapshot. Keep clients isolated and escalate any
unmatched employee, missing history, ambiguous binding or exhausted generation.
An Atlas-only `not_applicable` result cannot clear a Reference-only account.

The worker locks the policy and employee account and inspects Reference
before dispatching a suspension. A matching operation can resume its drain.
If a different retained operation has reached or passed the Atlas generation,
only a current pending or failed disable/remove may be superseded by an
owner routine. It appends a disable at the retained generation plus one and
records both generations and the operation IDs under `generation_reconciled`.
The next dispatch inspects again. No grant, setup or reset can use this path.
Keep connectivity restricted until the replacement receipt and a fresh
inspection establish effective suspension. Never edit generations manually.

For grants, a committed dispatch marker survives lost Atlas results.
The worker checks authority again under the shared policy lock. First-attempt
denial makes no target call. After a possible dispatch, lost authority allows
inspection only. A confirmed departure from the last applied state schedules
a durable disable in the same transaction as the inspection audit. Failed
inspection leaves the outcome unverified and retries with backoff.
