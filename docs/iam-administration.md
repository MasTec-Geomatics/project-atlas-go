# IAM administration API

Phase 5 implements the application administration boundary of
[ADR 0028](adr/0028-centralized-identity-and-access-management.md).
Apply Atlas migrations through 00018 before starting the Phase 6 API. Preserve
the [pre-provisioning snapshot and activation order](iam-transition.md).
Drain readers and writers, including the old API, before applying 00010
to the isolated candidate. It gives each assignment a unique ID and
rewrites the assignment table under an exclusive lock. Rehearse the
duration and disk requirements before rollout. Migration 00011
adds employee versions, enrollments, receipts and external effects.
Migration 00012 records the current deactivation operation on the employee.
Reconcile outstanding pre-migration effects separately. Existing inactive
rows have no verified generation and cannot authorize a delayed revoke.
[Database access management](iam-database.md) adds the isolated worker and
credential APIs. The administrative UI remains [Phase 7](iam-roadmap.md).

## Requests

Use the [OpenAPI contract](../contracts/openapi.json) under `/api/v1/iam`.
All calls require a bearer credential. Missing, expired or stale credentials
return 401. Denied access returns 403. Unavailable verification, policy or
audit infrastructure returns 503. Do not cache responses.
The API rejects malformed JSON, unknown actions and invalid request
parameters with 400 before creating a command audit event. The command
service records invalid field combinations as denied attempts. Events
without a known employee ID use the target `unresolved`.

| Read | Permission | Result |
| --- | --- | --- |
| `GET /employees` | `manage_employees` | Employee ID, version, contact details, status and pending effects |
| `GET /employees/{id}/access` | `manage_employees` | Permission union and contributing assignments, including IDs and role versions |
| `GET /employees/{id}/links` | `manage_identities` | Exact pairs and retirement state |
| `GET /employees/{id}/enrollments` | `manage_identities` | Challenges, requester, expiry and state |
| `GET /roles` and `GET /permissions` | `manage_roles` | Editable roles and read-only permission catalog |
| `GET /audit` | `review_audit` | Allowlisted actor, target, outcome, reason, timestamp and correlation fields |

Keep integer IDs, version preconditions and pagination cursors as decimal
strings throughout the client. For example, send `"user_id":"9007199254740993"`
and `"version":"1"`. Values range from 1 through 9223372036854775807 with
no leading zeros. Audit actor `"0"` denotes a service or unauthenticated
actor. Assignment, enrollment and operation IDs remain UUID strings.

Employee and role lists use an exclusive `after` ID. Audit lists newest
first with an exclusive `before` ID. Omit the cursor for the first page.
Zero is invalid. Use the last ID unchanged for the next page of up to 100 entries.
For an unknown employee, the access, link and enrollment reads return empty
collections. Confirm employee existence through the employee list.
The access report assumes fresh authentication. It retains assignment IDs
for revocation even when those assignments confer no permissions.

Use JSON and a unique, nonblank `Idempotency-Key` header of at most 128
UTF-8 bytes for each POST. The explicit key overrides shared client headers.
Keep the same key and body for an administrative retry. Never automatically retry employee credential redemption. Keys are scoped to the actor and command family.
Proof keys use the verified pair. A successful retry returns the original
operation ID. Changed parameters or a stale version return 409. Reconcile
an uncertain commit using the receipt and correlated events before making
another decision. Never put credentials or contact details in a key.

### Employee and identity changes

`POST /employees` requires `manage_employees` at admission. Changes require
full administrative authority again inside the serialized transaction.
Administrators cannot act on themselves. Use the current `user_id` and
employee `version` for every action after creation.

1. Send `create_employee` with `name` and `email`. The pending employee
   has no rights. Use `edit_employee` to replace both contact fields.
2. Send `invite` with the exact configured `issuer`. Omit `subject` for
   Clerk signup. An adapter that supports an intended subject must bind
   that exact subject. The returned enrollment ID only identifies the
   challenge. Delivery can be pending, sent, unsupported or ambiguous.
   Retries only look up delivery, even after interruption before dispatch.
   Reconcile unknown outcomes with the provider. If the invite reserves the
   exact issuer and subject, `link` for that pair returns 409 until expiry.
   After expiry, the next attempt releases the reservation. A contact edit
   invalidates the challenge even if dispatch has begun. The response and
   retries report `expired` for that challenge. The receipt and audit trail
   retain known delivery evidence. Expiry cannot recall a message.
3. The invited account submits `enrollment_id` to `POST /enrollments/prove`
   using its own verified bearer and a fresh authentication within five
   minutes. This operation admits an unlinked identity solely to prove
   control. Email matches cannot satisfy proof. A challenge lasts at most
   24 hours and proof shortens the confirmation window. Proof grants no
   application rights.
4. An authorized administrator explicitly submits `confirm` with the
   enrollment ID before expiry. Only successful confirmation activates
   the pending employee and binds the exact pair. Assign roles separately.

For an existing provider account, use `link` with the independently verified
issuer and subject. This also works for a pending employee who missed the
confirmation window after signup. Initiate a new challenge and repeat proof
and explicit confirmation. No new signup email is sent. Confirmation activates
a pending employee without granting roles.
Use `recover` with the replacement pair and prior `link_id` to replace a
binding. Both require proof of the new identity. Privileged changes and
recovery require a second independent administrator to confirm. Use
`unlink` with the current link ID. Confirm an awaiting-approval result
with the independent administrator. Retired pairs cannot be reassigned.

`deactivate` removes assignments, invalidates challenges, advances the
session cutoff and records database suspension and provider revocation
in the local transaction. Local denial holds while effects
remain pending. `reactivate` requires fresh authentication and separate
access decisions. While a provider revocation is running, reactivation
returns 409. Retry after revocation finishes and check the current version.
The provider call requires a pending effect for the employee's current
deactivation ID under the employee lock. Contact edits advance the edit
version but preserve that ID. Reactivation clears it. A later deactivation
creates a new ID, so an earlier attempt cannot revoke newer sessions.
Never infer database suspension from local denial.

The employee list shows unresolved work in `pending_effects`. Its
`database_suspension` field shows `pending` if any suspension still needs
verification, including after reactivation. Otherwise it reports the current
deactivation outcome. The worker records `confirmed` after verification.
An employee with no Atlas database account history at deactivation receives
`not_applicable` immediately. With no current effect the field is `none`.
Provider revocation proceeds independently.
See [database execution](iam-database.md) and [provider reconciliation](iam-provider.md) for worker responsibilities. Replaying a deactivation does not revoke
later sessions. Inspect outstanding
effects and verify provider-side revocation separately before reactivation.

### Role changes

`POST /roles` requires `manage_roles` and the full delegation checks in
[application RBAC](application-rbac.md). Use `create_role` or `edit_role`
with a name and the full desired permission list. An empty or omitted list
clears grants on edit. Every existing role command uses `role_id` and its
current `version`. Use `retire_role` to stop a role contributing permissions.
`assign_role` and `revoke_role` also require `user_id`. Read the employee's
access before revoking and supply the exact `assignment_id`. A replacement
grant has a different ID even when the role version has not changed. On
conflict, reread and review the replacement before issuing another command.

## Clerk and release evidence

Supply `CLERK_SECRET_KEY` to the API and isolated IAM worker through Doppler for the same
tenant as the [verifier](identity-foundation.md). Leave it unset for
unsupported invitations and unconfirmed provider revocation. Never pass it
to browser builds or ETL workers. The pinned Clerk Go SDK sends the
[invitation](https://clerk.com/docs/reference/backend/invitations/create-invitation)
with only the enrollment ID in backend-controlled
[public metadata](https://clerk.com/docs/guides/users/extending). The API
looks up the verified subject through Clerk and checks that binding.
Keep metadata free of secrets. The adapter discards invitation URLs.
It revokes pending sessions before active ones and checks each list
until empty. Incomplete attempts remain pending.
Test real delivery, metadata propagation, session revocation,
rate limits and outage recovery in an authorized isolated tenant before
release. Local evidence uses test adapters and loopback HTTP fixtures.

## Atlas grants

Configure the API with distinct, non-owner PostgreSQL logins. The ordinary
Atlas pool uses `ATLAS_DATABASE_URL` and the [authorization grants](application-rbac.md#database-access).
It checks permissions and records denials through restricted functions.
A rejected role command uses `audit.deny_policy` on this pool even when
the separate IAM approval login is unavailable. The function cannot
record a successful mutation or change authorization state.
Only the IAM administration handlers use the second Atlas pool. It reuses
the Atlas endpoint and TLS settings with `ATLAS_IAM_USER` and
`ATLAS_IAM_PASSWORD` from Doppler. Both are required and must differ from
ordinary and reference credentials. Readiness checks all three pools.

Apply the [Atlas grants](../deploy/local/atlas-grants.sql) after migrations.
Use `atlas_api` for ordinary access and `atlas_iam` for administration.
Provide the separate `atlas_iam_authority` password through
`ATLAS_IAM_AUTHORITY_PASSWORD`. Never reuse either runtime password.
[Independent authorization](iam-control.md#independent-authorization)
is required for IAM writer changes, including policy, lifecycle and audit events. Do not grant membership between them or reuse a
migration, provisioning or owner account. Check existing grants and role
memberships before rollout. GRANT statements do not remove older privileges.

The IAM login needs CONNECT on atlas, USAGE on `atlas_auth` and `audit`,
and the following privileges. Only the provider view can confirm an
external effect. Database suspension remains outside this login's authority.

| Object in `atlas_auth` unless qualified | Privileges |
| --- | --- |
| `users` | SELECT, INSERT of name and email, UPDATE of name, email, status and updated_at |
| `external_identities` | SELECT, INSERT of user_id, issuer and subject, UPDATE of retired_at |
| `permissions`, `policy_activation`, `effective_permissions` | SELECT |
| `roles` | SELECT, INSERT of name, UPDATE of name and retired_at |
| `role_permissions` | SELECT, INSERT and DELETE |
| `user_roles` | SELECT, INSERT of user_id and role_id, DELETE |
| `policy_receipts` | SELECT and INSERT |
| `lifecycle_receipts` | SELECT, INSERT and UPDATE of state |
| `external_effects` | SELECT only |
| `provider_revocations` | SELECT and UPDATE of state on the filtered view |
| `enrollments` | SELECT, INSERT and UPDATE of state, subject and expires_at |
| `full_admin(bigint)` | EXECUTE |
| `audit.iam_events` | INSERT and SELECT of id, occurred_at, actor_id, actor_kind, target_type, target_id, action, outcome, reason_code and correlation_id |

Apply the additional [database intent grants](../deploy/local/iam-control.sql) for Phase 6.
Do not grant audit UPDATE or DELETE. The API excludes raw change documents,
provider payloads and service login names from its audit responses.
