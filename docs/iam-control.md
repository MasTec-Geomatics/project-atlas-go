# Database access control in Atlas

The API uses the IAM administration pool to read and request access.
The worker uses a separate Atlas login and pool for authorization, execution
records and reconciliation. Install `deploy/local/iam-control.sql` as the
Atlas owner after migrations and `atlas-grants.sql`. Neither connection
provides reference-side execution rights.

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
