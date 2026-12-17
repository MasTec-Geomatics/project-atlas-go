# Database access management

Phase 6 implements the [delegated administration decision](adr/0028-centralized-identity-and-access-management.md).
PostgreSQL logins remain separate from Atlas roles. Neither an application
administrator nor the identity provider chooses an employee's SQL password.

## API

Use the [administration contract](iam-administration.md) under `/api/v1/iam`.
Each command needs an independent, nonblank `Idempotency-Key` of at most
128 UTF-8 bytes. Read the [command rules](iam-control.md) before submitting.

| Method and path | Permission | Purpose |
| --- | --- | --- |
| GET `/employees/{id}/database` | manage_database | Inspect desired access, operation and last catalog observation |
| POST `/database` | manage_database | Submit an action for another employee |
| GET `/database/self` | use_application | Inspect personal status and setup operation ID |
| POST `/database/credential` | use_application | Redeem setup or rotate a personal password over HTTPS |

Send positive decimal strings for `user_id` and `version`. Omit the
version on create. A missing version on read means no managed account.
A 200 response to an administrative change can mean pending. Re-read
until the desired group, observed group, login status and generation
are verified. Review inherited access and drift. Treat unknown access
as an incident when offboarding. Never infer termination from NOLOGIN.

For setup submit `action=setup`, the current `operation_id`, `version`
and a write-only `password` after fresh authentication. For rotation use
`action=rotate` and omit the operation ID. Use a nonblank password of up
to 1024 Unicode characters, unchanged by the PRECIS opaque string profile
and NFKC normalization. Exclude characters that SASLprep removes
([RFC 3454, table B.1](https://www.rfc-editor.org/rfc/rfc3454#appendix-B.1)).
The existing Go text module provides the same profile used by pgx.
Refuse unstable representations so a client falling back to raw bytes
cannot silently authenticate with different input. Do not cache requests,
record bodies or automatically retry. If the outcome is uncertain, check
the current account and obtain fresh setup after containment.

## Private services

1. Apply the Atlas and reference migrations, including both independent
   River schemas. Install [control grants](../deploy/local/iam-control.sql)
   and [provider grants](../deploy/local/iam-provider.sql) after the API
   grants. Follow the [privileged target installation](iam-target.md).
   Ordinary migration runners do not install cluster administration rights.
2. Run `atlas-iam-worker` separately. Supply credential-free verify-full
   database URLs with trusted CA paths and `PGUSER=atlas_iam_worker` and
   `PGPASSWORD` for dispatch and control. The worker also needs
   `ATLAS_IAM_WORKER_AUTHORITY_PASSWORD` for the separate
   `atlas_iam_worker_authority` login on Atlas. Follow the
   [approval and upgrade procedure](iam-control.md#independent-authorization).
   Only the worker receives
   `ATLAS_EXECUTOR_USER=atlas_iam_executor` and its distinct
   `ATLAS_EXECUTOR_PASSWORD` for a separate reference pool. Keep secrets
   outside the checkout. Configure the same Clerk verification settings
   and backend tenant for [provider reconciliation](iam-provider.md).
3. On both services supply `ATLAS_IAM_CA`, `ATLAS_IAM_CERT` and
   `ATLAS_IAM_KEY` as file paths. Issue separate certificates with a
   dedicated trust root, client DNS name `api` and server DNS name matching
   the API's `ATLAS_IAM_ENDPOINT` (locally `https://iam-worker:8443`).
   The private worker listens on `ATLAS_IAM_ADDR`, default `:8443`.
   Keep it off public ingress. Missing handoff configuration disables
   redemption. The worker independently checks the employee bearer session.
4. Set `ATLAS_HTTPS_CERT` and `ATLAS_HTTPS_KEY` on the API to serve TLS
   on port 8444. Route credential submissions through verified HTTPS all
   the way to this listener. The HTTP listener rejects even forwarded
   credential requests. Follow the [local TLS instructions](../deploy/local/README.md).
   The API derives a salted SCRAM-SHA-256 verifier in memory with 32,768
   iterations. Only the synchronous mutually authenticated TLS 1.3 path
   carries that verifier. Disable request and bind logging on this path.

## Dispatch and recovery

Every five seconds the worker scans durable intents and submits operation
IDs under River kind `atlas_iam_v1` in `atlas_iam_jobs`, queue `iam`.
One execution slot per worker handles urgent jobs at priority 1 ahead of
ordinary priority 3 jobs. River allows five attempts per job with a
one-minute timeout. Active jobs deduplicate by operation ID. Atlas rescans
unfinished work independently and the target enforces generation and
receipt checks. ETL continues to use `atlas_jobs` and the default queue.

Alert on `iam_queue_unavailable`, `iam_dispatch_unverified`,
`iam_access_unverified`, `iam_credential_unverified`,
`iam_worker_stopped`, `iam_shutdown_unconfirmed` or
`iam_provider_unverified`, missing worker health and pending offboarding.
Escalate immediately to the database or identity operator and follow the
[recovery procedure](iam-control.md#recovery). On rollback pause grants
and credential submissions, retain both histories and continue revocation
coverage. Never restore login privileges by rolling back application code.
Before release rehearse restore, client certificates, external audit
coverage, real provider operations and QGIS access on authorized fixtures.

## Reading enforcement status

Use `current` to distinguish the latest intent from a superseded idempotency
receipt. Compare `desired` and `group` with `observed` and `observed_group`.
The operation `state` describes processing. An applied operation or historical
`termination_receipt` alone cannot establish current access. Only rely on
`terminated` with fresh verification for the current operation. Expired or
unavailable verification reports unknown access. A queued re-enable requires
a fresh inspection matching the previous applied suspension and its receipt.

| Recovery status | Response |
| --- | --- |
| `inspect_grant`, `inspect_revoked` | Await target inspection. Revoked authority prohibits replay. |
| `verify_suspension`, `verify_reenable` | Keep connectivity restricted and restore inspection before proceeding. |
| `review_binding`, `generation_exhausted` | Isolate clients and escalate to the authorized database operator. |

If authority was revoked and the binding is ambiguous, the API reports
`review_binding` while the worker retains `inspect_revoked` in storage.
Restoring manager permissions cannot restart that grant.

Follow the [recovery runbook](iam-control.md#independent-database-recovery).
