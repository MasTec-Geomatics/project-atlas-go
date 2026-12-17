# Sign-in and first administrator

Clerk authenticates users through the [browser adapter](../web/src/auth/ClerkSession.tsx) and [Go verifier](../api/internal/identity/verifier.go). The API resolves an exact issuer and subject to an active Atlas user. A matching email or name never links an account. Signing in never creates a user or grants a role. See [application permissions](application-rbac.md) for routine administration.

## Configure sign-in

1. Configure the tenant's [Clerk session token](https://clerk.com/docs/guides/sessions/session-tokens) with exactly one audience matching `ATLAS_API_AUDIENCE`. Set `CLERK_ISSUER` to the exact HTTPS issuer and `ATLAS_WEB_ORIGIN` to the browser origin. Supply these settings to the API and bootstrap host through Doppler. The browser uses `VITE_CLERK_PUBLISHABLE_KEY`. Rebuild it after changing that public key.
2. Choose one trusted RSA verification key source. `CLERK_JWT_KEY` pins one PKIX PEM until restart. Alternatively, `CLERK_JWT_KEY_FILE` names a protected regular file containing one PEM of at most 16 KiB. Use at least 2048 bits. [Local Compose](../deploy/local/README.md) uses the inline option. File reads occur on demand at most once every 30 seconds. The verifier keeps one predecessor and accepts each cached key for at most two minutes after its last successful read. Replace files atomically. Restart with only the new key to exclude a compromised predecessor immediately.
3. Verify that the issuer, API and host clocks agree. The API checks a direct RS256 session JWT, authorized party, issuer, audience, subject, session ID, validity interval and expiry. An invalid session fails authentication. Missing verification infrastructure blocks protected access.
4. Verify signed authentication time for initial setup and accounts with a session cutoff. The verifier uses `auth_time` in Unix seconds, or the conservative lower bound calculated from `fva[0]` and `iat`. Refreshing a token alone does not prove a new sign-in.

## Reviewed host procedure

Use the [bootstrap command](../api/cmd/atlas-identity) once on an initialized database with no users, role assignments, policy activation or bootstrap record. Use the designated first administrator’s verified account. If legacy reference grants exist, only an exact legacy administrator pair may initialize the installation. Existing installations with users must follow the [upgrade procedure](#upgrading-an-existing-installation).

Build from `api/` with `go build -o /path/outside/checkout/atlas-identity ./cmd/atlas-identity`. Give the trusted operator temporary access to `atlas` through a host-only `ATLAS_PROVISION_DATABASE_URL`. Keep these credentials out of the API and worker. Verify the target environment, issuer and subject independently.

The temporary operator needs database connection and schema usage, plus the following grants in `atlas_auth`. Use a dedicated login so the database audit identifies the operator. No schema ownership or direct audit writes are needed.

- Read `users`, `roles`, `reference_roles`, `bootstrap` and `policy_activation`.
- Insert into `users`, `external_identities`, `bootstrap`, `user_roles` and `policy_activation`.

Pass one JSON object on standard input through a protected pipe. The token must prove a fresh sign-in within five minutes. The example uses fictional values. Never put tokens in arguments, history, logs or the checkout.

```json
{
  "request": {
    "issuer": "https://fixture.example.org",
    "subject": "user_fixture",
    "name": "Fixture Administrator",
    "email": "fixture@example.org"
  },
  "token": "<fresh session JWT>"
}
```

The command creates the first user, links the identity, assigns Admin and activates the policy in one transaction. Remove temporary operator access. Verify sign-in and use `/admin/access` for subsequent users. If the connection fails during commit, inspect the user, link, assignment, activation and audit history before retrying. Never clear the bootstrap record to regain access.

## Upgrading an existing installation

1. Rehearse on a protected copy. Back up both databases and cluster roles. Inventory existing users, external identities, assignments, role permissions, PostgreSQL memberships and pending external changes. Stop old access writers, drain traffic and isolate any retired services before migration.
2. Apply the forward migrations to both databases and use the updated [runtime grants](../deploy/local/README.md). Preserve existing identifiers, audit history and active assignments. Atlas migration 00019 moves obsolete workflow data to the owner-only `atlas_auth_archive` schema. Reference migration 00024 retires the former account automation. Historical records never authorize a new action.
3. Keep an active policy in place. For a legacy installation with users but no active policy, have a database administrator review the exact identity mappings, bootstrap record and assignments, including a sign-in-capable full administrator, before activating the policy. Use the [read-only comparison](../api/internal/provision/compare.sql) to review differences per issuer and subject. Investigate every unexpected grant. Keep disputed identities denied. There is no runtime fallback to legacy roles.
4. Review outstanding provider and database changes directly with their respective administrators. Check actual sign-ins, database logins, sessions and effective grants. Resolve pending removals before restoring connectivity. Disable obsolete service logins and retire their secrets. Verify the new and rollback slots against the current schema and permissions. Keep protected traffic closed if no compatible slot is available.

## Employee IDs after restore

A permanent Atlas user ID can appear as `employee:<id>` in newer reference history. Keep provisioning and all ID allocation stopped after restore until the owner verifies that missing IDs remain reserved and the next allocation exceeds every issued or reserved ID. Check retained audit and reference history and allocation evidence beyond the snapshot. The largest restored ID alone cannot establish safety. Discard stale allocator sessions and test on an isolated copy. Preserve original attribution and keep provisioning closed if the upper bound is unknown.
