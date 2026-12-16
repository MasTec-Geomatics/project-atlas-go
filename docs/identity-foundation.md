# Employee identity and sign-in

Phase 3 implements the [identity foundation](iam-roadmap.md) for the reference
API. Each protected request verifies a Clerk session and looks up an active
employee through an exact, unretired issuer and subject pair. The legacy grant
for that same pair determines the action. No sign-in creates an employee,
links a pair or grants a role. A shared name or email has no authority.

New reference load, check, inspection and source writes use `employee:<id>`
in the existing text actor fields. Existing records and service or import
actors remain intact. Interpret legacy history using its provenance. A prior
subject string alone cannot establish employee identity.

## Employee IDs after restore

An employee ID belongs to one person forever. A restored `atlas` sequence
can reissue a number still present in newer `reference` actor history.
Keep provisioning and all employee ID writers stopped after any restore
until the owner verifies allocation safety in isolation.

Reconcile employee mappings against retained reference history, audit
records and allocation evidence covering the interval after the snapshot.
Preserve original attribution and permanently reserve every missing ID.
Verify that the next allocation exceeds every ID ever issued or reserved,
including allocations absent from the restored rows. The largest restored
user ID alone cannot prove this. Discard stale allocator sessions and
verify a fresh allocation on an isolated copy. If the upper bound or
attribution is uncertain, keep provisioning closed for owner recovery.
Record the evidence and approval before resuming. This is an operator
gate rehearsed under IAM-8-M05 in the [acceptance plan](iam-acceptance.md).

## Configure an isolated candidate

1. Follow the [migration safeguards](iam-roadmap.md#migration-and-rollback).
   Take a protected backup and inventory legacy grants before applying
   `atlas` migrations 00003 and 00004 with the existing migration command. They add
   empty employee, link, seal and audit tables, prevent truncating grants and group transaction audit rows by correlation ID. They never backfill users.
   An unlinked legacy administrator will receive 403.
2. Configure the tenant's normal [Clerk session token](https://clerk.com/docs/guides/sessions/session-tokens)
   with exactly one `aud` matching `ATLAS_API_AUDIENCE`. Set `CLERK_ISSUER`
   to the exact HTTPS issuer and `ATLAS_WEB_ORIGIN` to the browser origin.
   Supply these to the API and provisioning host through Doppler.
   The browser uses only `VITE_CLERK_PUBLISHABLE_KEY`. Rebuild it after
   changing that public key. Prove issuance in each environment before use.
3. Choose one trusted RSA public key source. `CLERK_JWT_KEY` pins one PKIX
   PEM until restart. Alternatively, `CLERK_JWT_KEY_FILE` names a protected
   regular file (one PEM, at most 16 KiB) on the host or mounted read-only
   into the API. Use at least 2048 bits. Local Compose uses the inline option.
   File reads occur on demand at most once every 30 seconds. The API keeps
   one predecessor and accepts each cached key for at most two minutes
   after its last successful read. Replace files atomically. Plan for the
   refresh interval before issuing new tokens. Restart with only the new
   key to exclude a compromised predecessor immediately.
4. Verify the API database login has `CONNECT`, `USAGE` on `atlas_auth`
   and read access to the necessary columns of `users`, `external_identities`
   and `reference_roles`. Keep all identity writes, audit access and
   provisioning credentials out of the ordinary API and ETL worker.

Synchronize the API, operator and issuer clocks. The verifier applies no clock leeway to expiry or future validity claims.

The API requires a direct RS256 session JWT, valid time claims, expiry,
subject, session ID and matching authorized party. A missing audience fails
even with the right browser origin. Missing or invalid credentials return
401. A valid session without an active mapping or grant receives 403.
Unavailable verification or database policy returns 503. Without a configured
key, public routes remain available and protected access stays closed.

## Reviewed host procedure

Use a trusted host with a dedicated operator login. Build from `api/` with
`go build -o /path/outside/checkout/atlas-identity ./cmd/atlas-identity`.
The command accepts one JSON object of up to 64 KiB on standard input.
An approved local process must supply it over a protected pipe and close
the pipe. Never place session proofs in arguments, shell history, logs,
tickets, files in the checkout or chat. The command has no HTTP route.

The operator verifies the owner's recorded authorization for the environment,
action, permanent employee or designated new employee, exact old and new
pairs, grants and independent approver. Confirm each participant's intent
for this specific change. Stop on any discrepancy. The ticket ID is an
audit reference. The CLI verifies session control and database authority.
It cannot verify the external approval record or infer consent from a token.

Keep `ATLAS_PROVISION_DATABASE_URL` in a separate host-only Doppler scope.
It must target `atlas`. Grant the trusted operator `CONNECT` plus the following
privileges only for the maintenance window. This login can create administrators.
Never give it to a browser or application service.

| Object | Privileges |
| --- | --- |
| Schemas `atlas_auth` and `audit` | USAGE |
| `atlas_auth.users`, `external_identities`, `reference_roles`, `bootstrap` | SELECT, INSERT and MAINTAIN for the serialized [table locks](https://www.postgresql.org/docs/18/sql-lock.html) |
| `atlas_auth.users` | UPDATE on authentication_cutoff and updated_at |
| `atlas_auth.external_identities` | UPDATE on retired_at |
| `audit.iam_events` | INSERT |

The top-level fields are `request`, `token` (target session JWT) and
`approver_token` (independent administrator session JWT for link and migrate).
Both sessions must remain unexpired and authenticated within the last five minutes. The command rechecks both after acquiring locks and before commit. Use a trusted
signed integer `auth_time` in Unix seconds or the conservative lower bound
from Clerk's first factor verification age `fva[0]` and `iat`. The latter
subtracts one additional minute for rounding. Refreshing a token alone
does not prove fresh authentication. Missing freshness evidence blocks
provisioning and access to accounts with a cutoff.

Every request includes `action`, `issuer`, `subject` and `approval` (a nonsecret
ticket identifier of 1–100 ASCII letters, digits, underscores or hyphens).
Use a positive `user_id` for a known active employee or supply `name` and
`email` for an explicitly approved new employee. The following example
shows only the nested request with fictional values.

```json
{
  "action": "bootstrap",
  "issuer": "https://fixture.example.org",
  "subject": "user_fixture",
  "name": "Fixture Administrator",
  "email": "fixture@example.org",
  "approval": "IAM-001"
}
```

- **bootstrap** requires the confirmed pair of an existing legacy admin
  whenever one exists. Otherwise the owner must designate the first admin.
  Run once. Employee, link, admin grant, audit decision and seal commit
  together. A replay or concurrent loser is denied and audited.
- **link** requires `approver_id` for a different active linked administrator
  with a current admin grant. Only reviewed pairs with existing legacy
  grants are eligible. Each pair gets one link across all its roles.
  Repeating an identical mapping reuses it. Verify a second administrator
  through this path before migration or cutover. If no second approved
  grant exists, obtain it through the authorized legacy grant process.
- **migrate** additionally requires `user_id`, `previous_issuer` and
  `previous_subject`. Supply the verified replacement pair as the target.
  It must have no prior link or grants. The command copies the old grants,
  checks the replacement, retires the old link, retains history and advances
  the employee cutoff atomically. Authenticate again after the cutoff.
  Check the old and new sessions and independently verify both administrators.

The command's 30-second deadline includes reading the protected pipe.
Rollback and the independent refusal audit each have a separate five-second
budget. A confirmed commit rejection is audited as a failure. A lost reply
can leave a committed success, so the command reports uncertainty without
writing a contradictory failure.

Record the returned employee ID. After an uncertain commit, reconcile the
seal, links, grant rows and audit decisions before a retry. Never unseal
bootstrap or reuse a retired pair. Stop for owner-controlled recovery if
administrator control is lost. Do not expose an old authorizer that can
still use historical grants. Keep the candidate isolated until the
[release gates](release-readiness.md) are satisfied. Phase 4 owns the role
graph and live policy changes. Invitations, ongoing employee administration,
PostgreSQL login delegation and administrative UI remain future phases.
