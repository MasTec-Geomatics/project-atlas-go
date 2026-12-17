# Application permissions

Phase 4 implements [ADR 0028](adr/0028-centralized-identity-and-access-management.md)
for the current reference API. Apply the forward migrations through 00009
and follow the [reviewed transition](iam-transition.md) before allowing
traffic. Phase 3 binaries still consult legacy grants. Keep them unreachable
after switching, including on standby slots.

## Decisions

The authorizer verifies the session and reads the active issuer and subject
binding, employee, cutoff, activation and effective permission in a single
database snapshot. Each request uses the union of explicit grants on the
employee's non-retired roles. Role labels have no authority. The catalog
rejects wildcards and a new entry starts with no grants. The three starter
roles are editable. These are their initial permission sets.

| Seed | Explicit permissions at installation |
| --- | --- |
| Standard user | `use_application`, `view_profile` |
| Maintainer | Both general permissions plus the eleven reference permissions below |
| Admin | All thirteen above plus `manage_registry`, `manage_employees`, `manage_identities`, `manage_roles`, `manage_assignments`, `manage_database`, `review_audit` |

The final seven permissions constitute full administrative authority.
Application permissions never imply a database login. Each protected
[OpenAPI operation](../contracts/openapi.json) names its required capability
in `x-atlas-permission`.

| Permission | Reference operation |
| --- | --- |
| `view_reference` | GET layers, sources, loads and source check results |
| `submit_loads` | Submit a load batch |
| `cancel_loads` | Cancel a run |
| `check_sources` | Submit and stream source checks |
| `inspect_sources` | Inspect a source draft and stream diagnostics |
| `edit_sources` | Create or revise a source |
| `import_sources` | Preview or apply an import |
| `retry_loads`, `rollback_sources`, `schedule_loads`, `publish_reference` | Separate permissions for controls without a current HTTP operation |

Health and static state codes remain public. Missing or invalid credentials
and sessions invalidated by a cutoff return 401. Unlinked subjects, inactive
employees with otherwise valid sessions and missing grants receive 403.
Unavailable verification, policy lookup or denial recording returns 503.
Responses contain fixed descriptions. An unavailable database can prevent
durable denial evidence. No stored allow is reused.

## Revocation and writes

The reference store is separate. Admission is the last authoritative check
before submission or mutation, after body processing. Recheck the same
employee and pair before sending each protected stream event. New requests
and pre-write checks require an unexpired credential. An open response
retains the verified issuer, subject, employee ID and authentication time.
Each event checks the live link, cutoff, employee status, activation and
permission. Expiry of the original bearer token alone does not end that
response. Even a final timeout event requires a successful check. A refusal
before the first event uses the HTTP error status. After streaming begins
the connection ends without disclosing another event. Work already committed
to River continues under service authority with its original actor and
unchanged payload. New requests require a fresh decision. On a 401 or 403
the current browser session clears protected queries, aborts subscriptions
and offers a retry. A late response from a replaced session cannot clear
its successor. Administrative navigation and permission refresh belong to
Phase 7.

[Policy changes](../api/internal/policy/policy.go) run in READ COMMITTED
transactions. Acquire transaction advisory lock 28004 before reading
authority. Check the actor's verified binding, expiry, cutoff, activation
and full authority again after the wait. The same lock covers host commands
and direct changes through statement triggers. The database checks the
final graph at commit. Once activated it must retain a seal and at least
one active employee with an active link, a usable cutoff and all seven
administrative permissions. Deactivation removes assignments. Both
deactivation and link retirement advance the cutoff. Reactivation alone
restores neither old grants nor stale sessions.

Use the current role version for every existing role operation. Edits and
retirement advance the version. Stale changes return `policy.ErrConflict`.
An actor cannot grant outside their effective set, self-assign or add
permissions to a role they hold. A successful change stores a receipt keyed
by actor and a digest of the operation key. Replaying the identical request
after checking authority returns the original result without reapplying a
revoked grant. A different request under the same key conflicts. Reconcile
uncertain commits against receipts and audit before retry. The [administration API](iam-administration.md) also requires the
current assignment ID on every revoke.

## Database access

Give the ordinary API login CONNECT to atlas and USAGE on `atlas_auth` and `audit`.
Grant SELECT on the lookup columns of `users` and `external_identities`,
the `effective_permissions` view and `policy_activation`. Grant EXECUTE
on `audit.deny_permission(bigint,text,text)`. The function can write only
denials. It accepts any existing employee ID, including an employee without
an identity link. Zero records an unauthenticated actor. It records a
registered permission or unknown marker, fixed reason code and correlation ID. It
cannot record successful grants. The same pool can execute
`audit.deny_policy` to record a rejected role command after rollback.
The function resolves the supplied employee and provider binding, restricts
actions and reasons, and fixes the outcome to `denied`. Neither denial
function confers authority or supplies evidence for worker execution.
Reference authorization requires no legacy or audit table
access. The [administration API](iam-administration.md#atlas-grants) uses
a separate restricted login and connection pool. Never grant the ordinary
login IAM writes, direct audit access or membership in the IAM role.

Use a separate restricted policy writer as exercised by the
[policy fixture](../api/internal/policy/policy_test.go). Keep host and policy
writer privileges away from ordinary request and ETL pools. Successful
writes correlate the employee decision with database login events and
allowlisted changes. Rejected or failed changes use a separate bounded
audit after rollback. Exceptional direct administrative edits must acquire
the same advisory lock before reading state. A database trigger advances the
role version once per transaction for every changed definition or permission
set, including direct SQL changes. Retain the database audit and
compare the effective graph again before reopening.

[Acceptance evidence](iam-acceptance.md) uses disposable PostGIS fixtures.
The concurrency test holds the first transaction open after its mutation,
checks that the second backend is blocked by the first, then commits and
checks the refusal. It exercises all 25 ordered pairs of edit, retirement,
unlink, deactivation and assignment removal. This does not establish live
provider availability, production grants or safe ingress routing.
