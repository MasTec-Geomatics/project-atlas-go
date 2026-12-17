# Provider reconciliation

The isolated IAM worker periodically scans Atlas after migration 00014.
Apply [the provider grants](../deploy/local/iam-provider.sql) on Atlas
as the owner. Configure the same Clerk issuer and tenant as the
[administration API](iam-administration.md). Keep the management key in
Doppler and outside the browser, ETL services, queues and logs.

Each scan handles up to four due items, prioritizing session revocations.
The worker locks one intent at a time and obtains transaction approval
before calling the provider. If approval fails, the claim rolls back
without contacting the provider or spending an attempt. The ten-second
budget per item includes approval and provider I/O. A provider timeout counts as an attempt. Worker
shutdown releases an unconfirmed claim without spending an attempt
and preserves a confirmed result during bounded cleanup. The next
attempt checks remote state again. Unconfirmed attempts back off for
one, two, four and eight minutes. After five worker attempts, automated
retries stop. The audit outcome `failed` means the worker exhausted its
attempts without confirmation. The external result is still unknown.

## Session revocation

Deactivation records immutable link IDs alongside the existing effect.
The API still attempts immediate revocation. Before contacting Clerk,
both paths take the employee lock and verify the current deactivation
ID and pending effect. Contact edits preserve the ID. Reactivation clears
it and prevents stale attempts from affecting new sessions.

For pending deactivations at upgrade, migration 00014 includes all
permanently bound pairs for the current generation, since some may have
retired after deactivation. Effects without a matching generation stay
visible for manual review. Never infer revocation from local denial.

## Superseded invitation

From migration 00017, the first change to an employee's name, address,
status or authentication cutoff that expires an outstanding invitation
also records the original recipient in the restricted retry table.
A later address correction cannot replace that target or queue it twice.
The worker checks the original issuer, address and exact enrollment
metadata against a complete Clerk search result. The
[default search](https://clerk.com/docs/reference/backend/invitations/get-invitation-list)
excludes revoked invitations. If no match appears, the worker searches
revoked invitations separately to reconcile a lost response. Only one unambiguous
pending match permits [revocation](https://clerk.com/docs/reference/backend/invitations/revoke-invitation).
An [invitation](https://clerk.com/docs/reference/backend/types/backend-invitation)
already reported as revoked or expired needs no further action.
The worker clears the stored recipient on confirmation. It never resends
an invitation or changes the expired challenge. Clerk signup alone grants
no Atlas access.

## Escalation

Monitor `provider_revocation` and `invitation_revocation` audit events by
employee and original operation ID. Pending or ambiguous results require
follow-up until confirmed. Escalate exhausted attempts to an authorized
tenant administrator. Check provider state before taking further action.
Independently verify the current deactivation before terminating any
sessions. For accepted, missing or conflicting invitations, review the
provider account and enrollment metadata and keep the challenge expired.
Record the disposition against the operation in the incident record.
Previously superseded addresses lacking a retained target require the same
manual review. Exclude addresses, invitation URLs, credentials and raw
provider responses from audit and incident records.
