# Reference database IAM target

[ADR 0028](adr/0028-centralized-identity-and-access-management.md) assigns direct QGIS login
changes to a dedicated IAM worker. Its executor connection is separate from
both River and the Atlas authorization connection. The worker checks the
committed intent, employee, initiator and any one-use credential authorization
in Atlas before calling the reference target. Possession of the executor
credential permits these fixed operations, so keep it out of API, ETL, queue
and ordinary migration environments.

## Install and verify

1. In the intended PostgreSQL 18 cluster, provision the existing
   `reference_reader` and `reference_maintainer` groups as NOLOGIN and a
   dedicated `atlas_iam_executor` login. Grant the executor CONNECT on
   `reference` only. Remove PUBLIC database privileges on `atlas` and
   `reference`, PUBLIC schema CREATE and access to private loading schemas.
   Rehearse publication and default grants with the actual loader. This
   installation leaves publication, QGIS styles and restricted views alone.
2. Have the cluster administrator execute
   [iam-target.sql](../deploy/local/iam-target.sql) on `reference` with
   `psql -X -v ON_ERROR_STOP=1`. This opt-in transaction manages cluster roles
   outside normal migrations. The same administrator may rerun it. A fresh
   install refuses existing owner roles. Reruns retain pins and receipts.
   Reconnect executor sessions after installation.
3. Require `hostssl` and `scram-sha-256` in the first matching HBA rules,
   denying plaintext and alternate authentication for executor and managed
   logins. Restrict access to other databases too. Use a single host with
   `sslmode=verify-full` and a trusted root CA for the worker and QGIS.
   Server TLS alone cannot verify the client's hostname checks.
4. Inspect `atlas_iam.trusted()` as the installer and the grants under
   actual service identities. Do not provision if any check fails. Run
   `go test -race ./internal/dbtarget -run TestDatabaseTarget` from `api/`
   against disposable Testcontainers fixtures to exercise the boundary.

The installer owns the schema, pins, account registry and receipts.
`atlas_role_owner` is a non-login [role manager](https://www.postgresql.org/docs/18/sql-createrole.html)
with CREATEROLE and ADMIN on the two reference groups and managed accounts.
Its memberships deny SET and inheritance. `atlas_signal_owner` is a separate
non-login member of `pg_signal_backend` with no role administration rights.
Only its fixed drain function can signal on behalf of the worker. The
[definer routines](https://www.postgresql.org/docs/18/sql-createfunction.html)
pin the catalog search path with temporary objects last. PUBLIC has no
execution rights. Neither worker nor owner needs superuser.

Credential requests use extended protocol binds on an authenticated TLS
session. The target requires SCRAM authentication, zero
[parameter logging limits](https://www.postgresql.org/docs/18/runtime-config-logging.html)
including on errors, and no pgx tracer. Keep proxy, tracing and database
extensions that capture bind parameters or generated utility SQL off this
path. Only a transient SCRAM verifier reaches PostgreSQL. The reference
target stores no credential in its registry or receipts.

## Setup blocked by a starting session

If the approved login is still NOLOGIN and the only obstacle is an
unpublished session, Reference returns `setup_blocked` before changing
the password or recording a receipt. Atlas audits a failed attempt and
returns HTTP 409. The worker never resends the verifier or initiates
containment for this refusal alone. It compares subsequent inspections
with the last applied manager approval.

After the startup clears, read the current operation ID and version from
`GET /api/v1/iam/database/self`. Submit a fresh setup with those values,
a new idempotency key, fresh authentication and a newly supplied password.
The original approval must still authorize this employee and group. A
refusal never extends its expiry. If the change may have committed,
follow the uncertain-credential recovery procedure instead.

If the approval expires after a confirmed refusal, leave the login
disabled. A manager must issue `disable` against the current version,
wait for verified suspension and then explicitly request `reenable`
with the reviewed group and latest version. Use a different idempotency
key for each command. The employee can then redeem the new setup once.
Neither `reset` nor `assign` can renew a failed submission.

## Reconciliation

An employee ID determines the fixed ASCII login name. A cluster identifier,
database and group OIDs, and the registered login OID bind that name to the
installation. A collision or replaced OID is an incident. Stop changes,
verify ownership independently and quarantine the binding until reviewed.
After restore, keep access closed while revalidating pins, employee identity
allocation, roles and grants. Replay outstanding revocations first and expire
old setup authorizations before allowing fresh provisioning.

A transaction lock serializes changes per employee. The same operation UUID,
generation, action and group resume a pending drain or return the observed
outcome. Older requests cannot overwrite a newer result. A reset,
downgrade or removal commits NOLOGIN, credential invalidation and membership
changes before signaling across databases. A pending drain blocks setup and
new grants. Failed termination or unknown identity requires immediate
operator escalation. Check the registered OID and active sessions before
declaring offboarding complete. A known account with privilege drift may
still be disabled. Investigate and remove unexpected grants independently
before explicit re-enablement. Never retry a verifier after uncertain setup
or rotation. Reconcile actual access, reset and require fresh authentication.

### Connections racing NOLOGIN

The first drain runs in a separate read-committed transaction. The receipt
records the issuing top-level transaction ID, so releasing a savepoint
cannot authorize signaling before commit. Never use the receipt timestamp
as the admission cutoff. A client can pass the LOGIN check between receipt
creation and commit.

In [PostgreSQL 18 startup](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/utils/init/postinit.c),
the startup transaction spans the LOGIN check and publication of the
session user. The first drain saves the [virtual transaction IDs](https://www.postgresql.org/docs/18/view-pg-locks.html)
held after commit. This conservative boundary includes some newer
connections. Each scan samples the remaining locks before refreshing
activity. An unpublished backend still holding one of those transactions
keeps the receipt pending. Later arrivals cannot extend that set on retry.
PostgreSQL 18 [publishes the database and user together](https://github.com/postgres/postgres/blob/REL_18_STABLE/src/backend/utils/activity/backend_status.c).
A connected autovacuum worker has a database and no user. It cannot be a
starting client. A transaction missing both identifiers can delay completion
until it publishes or exits. Never terminate an unidentified backend.
Inspection retries transient startups four times at 25 ms intervals. An
unresolved startup alone withholds confirmation without creating another
suspension. A known live session still triggers containment.

Each call makes at most 16 scans, pausing 25 ms on unresolved identities.
It [waits up to 250 ms for exit](https://www.postgresql.org/docs/18/functions-admin.html#FUNCTIONS-ADMIN-SIGNAL)
per verified target PID and scans again. A timeout or exhausted retry
budget leaves the receipt pending. Redeliver the same operation to continue.
Only a fresh scan with no matching sessions or unresolved startup
transactions from the boundary permits completion. Inspection, re-enable
and setup independently check current sessions and unresolved startups
to catch access restored outside Atlas. Recheck startup ordering and rerun
the blocked-connection regression before changing PostgreSQL major versions.

## Audit evidence

The protected append-only `atlas_iam.events` table records managed catalog
changes in their committing transaction, keyed by operation UUID. Join this
with Atlas for the authenticated actor and with `atlas_iam.receipts` for drain
completion. The expected fields show the intended result and the observed
fields show the prior catalog state. Inspection also records unexpected
bindings and observed privilege drift, including changed group membership,
direct grants, ownership and unsafe login attributes. Each detection names
the observer. That identity cannot establish who made an out-of-band edit.

Catalog reconciliation can miss transient edits between checks. For a
complete out-of-band history, obtain protected hosting audit evidence for
cluster role, membership and object privilege changes across databases,
including the acting principal, target, timestamp, action and outcome.
Verify retention and redaction with the host before rollout. Exclude raw SQL,
bind parameters, passwords and verifiers from that evidence.
