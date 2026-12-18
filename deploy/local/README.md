# Local API and observability

## Doppler development configuration

Import [doppler.env.example](doppler.env.example) into a dedicated **development** config in Doppler. Fill in the blank credentials there. Keep the example free of secrets and never put a populated environment file in the checkout. The local Just recipes load the example as a baseline. Doppler values take precedence.

- Set `POSTGRES_PASSWORD`, `ATLAS_API_PASSWORD`, `ATLAS_ADMIN_PASSWORD`, `ATLAS_ETL_PASSWORD` and `ATLAS_GRAFANA_PASSWORD` to distinct generated single-line passwords for new volumes. On [retained volumes](#upgrading-a-retained-volume), supply existing credentials for existing logins. Bootstrap creates missing runtime logins without changing existing passwords.
- For sign-in, set `VITE_CLERK_PUBLISHABLE_KEY`, `CLERK_ISSUER`, `ATLAS_API_AUDIENCE` and `CLERK_JWT_KEY` from the same development instance. See the sign-in instructions below. The public key needs actual PEM line breaks. Sign-in needs no Clerk management key.
- Keep the database names `atlas` and `reference`, the Compose hostname `postgis` and the internal API port 8000. Compose supplies `PGUSER` and `PGPASSWORD` separately for each service. Use the credential-free database URLs in the example, including `sslmode=verify-full&sslrootcert=/db/ca.crt`. Update older Doppler overrides before starting. Never point this stack at a shared or production database. Startup applies migrations automatically.
- Use `ATLAS_API_PORT` for the host API port. Keep `ATLAS_WEB_ORIGIN` in sync with `ATLAS_WEB_PORT`. The published ports are restricted to loopback. The default Grafana login name is `admin`.

From the repository root, substitute your project and config names. Use the same config for every local command.

```bash
doppler run --project YOUR_PROJECT --config dev -- just local-up
# When finished, stop services and retain their volumes.
doppler run --project YOUR_PROJECT --config dev -- just local-down
```

Open [Atlas](http://localhost:18000/admin/reference/sources) and [Grafana](http://localhost:13000). The direct API listens on `127.0.0.1:18080`. Grafana provisions Prometheus, Loki, Tempo and the Atlas API health dashboard. Only the public Clerk publishable key and application version enter the web build. Avoid printing resolved Compose configuration because it contains passwords.

The API has separate authorization and administration pools on `atlas` and an ordinary pool on `reference`. Check `GET /api/health` for process liveness and `GET /api/ready` for database connectivity. On an isolated stack, stop PostGIS briefly, call readiness and capture the `X-Request-ID` from the 503 response. In Grafana Explore, query Loki with `{service_name="atlas-api"} | request_id="<id>"`, open the corresponding `trace_id` in Tempo and check `atlas_http_requests_total{http_response_status_code="503"}` in Prometheus. Start PostGIS and verify readiness returns 200 again.

This exercise was run locally. Grafana returned the correlated Loki log and Tempo error span, the Prometheus series for the 503 and the provisioned API dashboard. A deliberate DNS failure in an isolated queued load was also verified through the Loki worker event, matching Tempo extract span and Prometheus stage metric. Broader dashboard coverage is tracked in the implementation status.

The collector configuration follows Grafana's [Alloy OTLP pipeline](https://grafana.com/docs/alloy/latest/collect/opentelemetry-to-lgtm-stack/) and [Loki OTLP ingestion](https://grafana.com/docs/loki/latest/send-data/alloy/examples/alloy-otel-logs/) guidance.

## Local database migrations

Use `doppler run --project YOUR_PROJECT --config dev -- docker compose --env-file deploy/local/doppler.env.example -f deploy/local/compose.yaml run --build --rm migrate atlas` and then the same command with `reference`. Each database maintains its own Goose version history. The reference target also migrates the ETL River queue in `atlas_jobs`. The executable checks the connected database name before writing and applies only forward migrations. It is separate from the HTTP startup path.

To exercise fresh-volume startup after building the migration image, run `deploy/local/test-startup.sh`. It delays initialization in a disposable Compose project, runs both migrations, tests first and repeat grant setup, exercises the restricted logins over TLS and removes only that project’s volumes.

The one-shot `api-grants` service runs as the local owner after both migrations. It creates missing runtime logins, verifies existing logins without rotating their passwords and applies the [Atlas](atlas-grants.sql) and [reference](reference-api-grants.sql) grants. It also applies the [ETL worker privileges](worker-grants.sql). Only initialization, migration and the grant step use the database owner.

- `atlas_api` uses `ATLAS_API_PASSWORD` as its `PGPASSWORD` for [authorization and denials](../../docs/application-rbac.md#database-access) and reference operations.
- `atlas_admin` uses `ATLAS_ADMIN_PASSWORD` for user, role and permission changes in `atlas`. It cannot connect to `reference` or manage PostgreSQL roles. The web build and ETL worker receive neither API credential.
- `atlas_etl_worker` uses `ATLAS_ETL_PASSWORD` for ingestion and the ETL queue in `reference`. The worker can create publication objects in the ten approved schemas and use temporary tables.

Before reuse the grant job checks role attributes, membership in either direction, role-specific settings, permission to disable triggers, and object ownership outside the ETL loader exception. Resolve excessive grants before restarting services.

### Upgrading a retained volume

Before starting this version, back up both databases and cluster roles. Stop prior API instances and workers, including any orphaned containers. Keep the data volumes. For a volume that ran an earlier access-management build, have the database administrator do the following under isolation.

1. Set the retired service logins `atlas_iam`, `atlas_iam_worker`, `atlas_iam_authority`, `atlas_iam_worker_authority` and `atlas_iam_executor` to `NOLOGIN` where present. Drain their sessions and remove role memberships that could allow impersonation. Retire their secrets.
2. Keep `atlas_role_owner` and `atlas_signal_owner` at `NOLOGIN`. Remove their role creation, signaling and role administration privileges. Before revoking any dependent grant, preserve authorized reader and maintainer memberships under a DBA-controlled grantor. Review outstanding suspensions and disable affected direct logins before reconnecting clients.
3. Configure a new password for `atlas_admin`. Run the forward migrations with the required ownership privileges, including ownership of any retired privileged routines. Verify access against the saved inventory. Manage individual PostgreSQL logins, credentials, sessions and group memberships directly through the DBA. Disabling an Atlas account affects application access only.

The local grants restrict database connections and create missing `reference_reader` and `reference_maintainer` groups. New ETL publications use the [reader and maintainer defaults](../../docs/grants-rehearsal.md). Existing layer grants, restricted views, styles and ownership are preserved. Bootstrap revokes all database privileges from `PUBLIC` on `atlas` and `reference` before probing logins. Before upgrading a retained volume, verify explicit `CONNECT` grants for each approved login on its required databases. A login relying on `PUBLIC` will lose access. For a volume with previously published layers, review the [adoption checks](../../docs/cutover-runbook.md#approve-inherited-publication-targets) and arrange loader ownership of approved objects before refreshing them. The startup job never transfers ownership. Keep host provisioning credentials outside Compose and verify explicit database access for those logins.

### Local transport security

The network-isolated `tls` setup uses OpenSSL from the PostGIS image to issue a one-year development certificate. The issuing key exists only in temporary memory. PostgreSQL accepts TCP connections only over TLS with SCRAM, and clients verify the server name using the public certificate in `db-ca`.

For renewal, stop the local stack and replace the `db-ca` and `postgis-tls` certificate volumes together. Preserve the data volumes. Keep this setup local.

### Production PostgreSQL TLS

Use the database hostname in DNS, the certificate and every client connection. Use Certbot with the existing DNS provider’s [DNS-01 challenge](https://letsencrypt.org/docs/challenge-types/#dns-01-challenge) to obtain a publicly trusted Let's Encrypt certificate. Limit DNS access to validation records. Keep the database host private. For example, configure [native PostgreSQL TLS](https://www.postgresql.org/docs/18/ssl-tcp.html) in `postgresql.conf` with the actual hostname in place of `db.example.org`.

```ini
ssl = on
ssl_cert_file = '/etc/letsencrypt/live/db.example.org/fullchain.pem'
ssl_key_file = '/etc/letsencrypt/live/db.example.org/privkey.pem'
password_encryption = 'scram-sha-256'
```

Give PostgreSQL directory traversal and read access to the certificate and key. Keep the private key root-owned with mode `0640` and a dedicated PostgreSQL group. Use [Certbot's renewal timer and deploy hook](https://certbot.eff.org/docs/using.html#renewing-certificates) to reload PostgreSQL after successful renewal. Check the new certificate on a fresh connection.

In `pg_hba.conf`, allow only approved login, database and network combinations with `hostssl` and `scram-sha-256`. Remove overlapping plaintext rules. For example, `hostssl atlas atlas_api 192.0.2.10/32 scram-sha-256` allows one API host. Keep separate usernames and passwords for each service. Existing passwords must have [SCRAM verifiers](https://www.postgresql.org/docs/18/auth-password.html).

Use `postgres://db.example.org/atlas?sslmode=verify-full&sslrootcert=system` and the equivalent `reference` URL for all Atlas clients, including workers and host commands. Supply credentials separately. For QGIS and other [libpq clients](https://www.postgresql.org/docs/18/libpq-ssl.html), use `verify-full` with `sslrootcert=system` where supported or point `sslrootcert` to the existing system CA bundle. No client certificate is required.

### Reference API grants

In `reference`, grant `USAGE` on `atlas_etl` and `SELECT` on its `datasets`, `sources` and `source_revisions` tables for catalog reads. Add only the privileges needed for enabled operations. Unqualified names below belong to `atlas_etl`.

- For catalog edits, grant `SELECT` on `providers`, `INSERT` on `source_revisions` and `UPDATE (active_revision_id)` on `sources`. Creation also needs `INSERT` on `datasets` and `sources` and `USAGE` on the `api_source_ids` sequence.
- For load history and progress, grant `SELECT` on `executions`, `execution_sources`, `publications`, `artifact_checkpoints` and `stage_runs`. Source-check summaries also read `providers`, `source_observations` and `source_check_batches`.
- For load submission, grant `SELECT` on `providers`, `INSERT` on `executions` and `execution_sources` and `UPDATE (job_id)` on `executions`. Cancellation also updates execution and stage status and timestamps, records stage failures and needs `SELECT (execution_id)` and `DELETE` on `staged_features`.
- For manual checks, grant `SELECT` on `publications` and `executions` to pin the installed targets, then grant `SELECT` and `INSERT` on `source_check_batches` and `source_check_targets` and `UPDATE (job_id, total, status, finished_at)` on `source_check_batches`.
- Queue operations need `USAGE` on `atlas_jobs` and `SELECT` on `atlas_jobs.river_job`. Grant `INSERT` and sequence `USAGE` for enqueueing and `UPDATE` for cancellation. Keep migration and worker privileges separate.

## Rehearse source catalog adoption

On an isolated Python reference database or an approved read-only connection, export the rows under a read-only transaction. The following SQL returns a single JSON array. Keep that export in approved local storage because source URLs can contain sensitive material.

```sql
BEGIN READ ONLY;
SELECT coalesce(json_agg(row_to_json(src) ORDER BY src.id), '[]'::json)
FROM (
    SELECT id, layer, state, download_url, access_type, format, source_layer, file_name,
           keep, clip_to_state, license, attribution, is_enabled, is_heavy
    FROM public.sources
) AS src;
COMMIT;
```

Apply reference migrations to the isolated Go candidate. Validate without a database write, then import through the migration image.

```sh
doppler run --project YOUR_PROJECT --config dev -- docker compose --env-file deploy/local/doppler.env.example -f deploy/local/compose.yaml run --rm -T --entrypoint /usr/local/bin/atlas-catalog-import migrate < catalog.json
doppler run --project YOUR_PROJECT --config dev -- docker compose --env-file deploy/local/doppler.env.example -f deploy/local/compose.yaml run --rm -T --entrypoint /usr/local/bin/atlas-catalog-import migrate --apply --actor migration-fixture < catalog.json
```

A validation failure identifies legacy IDs and leaves the candidate catalog unchanged. Existing mappings are retained on repeat runs to preserve subsequent edits. The isolated seed rehearsal is documented in [Source inventory](../../docs/source-inventory.md).

## Reference catalog authorization

Run both migrations. Configure the development tenant to include exactly the configured `ATLAS_API_AUDIENCE` in the standard session token. Set the matching Clerk issuer and keys, rebuild the web image and recreate the API via Doppler. Follow the [host procedure](../../docs/identity-foundation.md) to bootstrap the designated administrator. For an existing installation, have the DBA [review existing identities and grants](../../docs/identity-foundation.md#upgrading-an-existing-installation) before switching. A legacy grant alone cannot authorize sign-in. Keep the provisioning login outside Compose.

Open `http://localhost:18000/admin/reference/sources` and sign in. For localhost, use the configured ingress port in both the origin and browser URL. For example, set `ATLAS_WEB_PORT=18001` and `ATLAS_WEB_ORIGIN=http://localhost:18001` in Doppler before starting the stack, then open `http://localhost:18001/admin/reference/sources`. The API compares the signed session's authorized party against that single origin. HTTP is allowed only in development for localhost, 127.0.0.1 or [::1]. All other origins and the Clerk issuer require HTTPS.

Open [Access administration](http://localhost:18000/admin/access) as an administrator to manage Atlas users, roles and permissions. Manage authentication through the identity provider. Even catalog reads require `view_reference` from [Atlas permissions](../../docs/application-rbac.md).

The ETL worker starts after migrations and grant setup. It uses a named artifact volume and configurable concurrency. The API and worker can be built and released separately. The default local stack serves the home page and keeps protected routes closed until sign-in is configured.

### State coverage and clipping

On **Reference Sources**, use **Filter by state** to see that state's sources together with federal sources. Disabled entries remain available for editing. Select a column heading to sort, then select it again to reverse the order. The filter also narrows update history and **Load available updates** to the selected state. **Check for updates** still scans all installed states.

On **Reference Loaders**, a state offers layers with enabled state or federal coverage. Atlas uses the state sources when available and falls back to the federal set. **All states (Federal only)** always uses federal sources. Load `boundaries.states` first or include it in the batch. Federal loads intersect features with the published outline for the target state before publication, even for older sources with clipping disabled. The state outline defines the mask and is never clipped against the previous outline. State-specific sources retain their own clipping setting. Missing or invalid outlines block clipped publication and leave the prior data in place.

### Reference load limits and progress

In **Reference Sources**, mark a source **Heavy** to limit simultaneous loads of large datasets. Maintainers and administrators can edit this setting. One heavy source makes the entire state load heavy. An existing job uses its original source configuration. Marking a source heavy also protects waiting jobs at their next admission. Clearing the flag does not remove protection from jobs already submitted as heavy. In-flight work continues.

Set the following worker settings in Doppler. The local example uses the Python scheduler limits.

| Setting | Example | Scope |
| --- | --- | --- |
| `ATLAS_WORKER_CONCURRENCY` | `4` | Total concurrent loads, 1–16. A value of 1 serializes all loads. |
| `ATLAS_MAX_HEAVY_LOADS` | `1` | Heavy loads within the total |
| `ATLAS_LOADS_PER_HOST` | `3` | Loads using each distinct source host |
| `ATLAS_HOST_LOAD_LIMITS` | `{"mft.rrc.texas.gov":1}` | JSON overrides by lowercase hostname. Use `{}` for none. |

Keep settings identical across workers sharing a reference database. Limits apply across workers. A job waiting for capacity frees its slot for eligible work. Provider requests still obey their own serialization and cooldown rules. Review source flags and storage headroom before increasing concurrency. Recreate the worker after draining active loads to apply environment changes.

On **Reference Loaders**, the all-states row counts finished states separately from queued, running, failed and canceled states. It shows active state codes, downloaded, unzipped and transformed bytes, and the percentage of transformed input read for PostGIS staging. Unknown totals show a spinner. Counters restart for a new source, transfer attempt or operation. A queued retry can show the prior stage failure. Counts cover the loads followed by the current page. Reloading attaches to active work and does not recover prior batch totals.

Each worker process uses two connection pools to the reference database. Downloads and version checks share a dedicated pool for provider advisory locks, so waits and long transfers leave connections available for River and stage updates. Both pools use the reference DSN's `pool_max_conns` limit (or the pgx default). Budget up to twice that limit per worker process. The provider pool opens connections on demand.

Reference operators can run **Check for updates** from the source catalog. The independent worker records HTTP availability and version comparisons against the validator saved with the installed load. Set `ATLAS_SOURCE_CHECK_INTERVAL_SECONDS` to enable scheduled checks in the isolated stack. An unset interval disables the schedule. The check observes the provider and does not submit a reload automatically.

The worker records an outstanding request before contacting a provider. On `provider_cooldown_record_failed` it briefly retries with the provider lock held. If the session closes without recording the result, the next lock owner applies the maximum supported Retry-After of 48 hours from recovery and logs `provider_cooldown_recovered`. This conservative delay affects only that provider and can also follow a worker crash during a successful request. Check reference database connectivity and write permissions. Do not clear an outstanding request merely to resume faster. Drain old workers before switching to the new protocol and run migration 00016 first.

For cooldown recovery, distinguish a provider response with a confirmed Retry-After from a lost response. Keep the full confirmed restriction in place. A `provider_cooldown_recovered` event indicates the outcome was unknown. Check the provider ID, worker shutdown logs and committed `provider_budgets.next_request_at` in the reference database. Keep that provider paused through the recovery deadline when in doubt. If an earlier restart is necessary, require independent provider confirmation of the safe retry time, owner approval and quiescent workers before a scoped budget correction. Preserve any longer confirmed restriction. Never send a test request to discover whether the restriction expired.

In development, open [API reference](http://localhost:18000/docs) to search generated operations and schemas. The examples illustrate streamed progress. The page reads only the local OpenAPI document at `/openapi.json` and does not submit requests on your behalf.

The worker reports the database-wide queued and running gauges and cumulative outcomes through OTLP. In Grafana, use `atlas_loads_queued`, `atlas_loads_running` and `atlas_loads_outcomes_total` grouped by `status`. Reconciling loads count as running. Use the maximum across workers sharing a database because they observe the same executions. The collector replaces the Python metrics scrape under ADR 0023. No public metrics endpoint is added.

### Shared download cache

Set `ATLAS_ARTIFACT_RETENTION_SECONDS` (default 604800) and `ATLAS_ARTIFACT_CACHE_BYTES` (default 68719476736) through Doppler to override the development template. The worker prunes the oldest eligible content on its reconciliation cycle. The capacity target is soft while workers hold shared leases or active recovery checkpoints require the bytes. Keep the existing per-download limit and size the disk for concurrent jobs as well. Stop old workers before enabling cleanup on their volume. Every consumer must use the same Linux volume with working advisory file locks. Do not use this cache as an archival store.

Successful direct-file checks can supply later loads with verified bytes for the same provider, host policy, state and URL after strong ETag revalidation. Service samples and share sessions are temporary. Coalescing unversioned downloads only applies to already submitted work. A timestamp supports version comparisons but cannot authorize artifact reuse on its own.
