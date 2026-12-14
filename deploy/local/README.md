# Local API and observability

Run `just local-up` from the repository root. The frontend and API share `http://127.0.0.1:18000` through Traefik. The direct development API listens on `127.0.0.1:18080` and Grafana listens on `127.0.0.1:13000`. Grafana provisions Prometheus, Loki, Tempo and the Atlas API health dashboard. The Compose file defines local-only fixture credentials and environment overrides for ports, signal retention, memory budgets, trace sampling and metrics collection.

The API uses separate connections to `atlas` and `reference`. Check `GET /api/health` for process liveness and `GET /api/ready` for database connectivity. On an isolated stack, stop PostGIS briefly, call readiness and capture the `X-Request-ID` from the 503 response. In Grafana Explore, query Loki with `{service_name="atlas-api"} | request_id="<id>"`, open the corresponding `trace_id` in Tempo and check `atlas_http_requests_total{http_response_status_code="503"}` in Prometheus. Start PostGIS and verify readiness returns 200 again.

This exercise was run locally. Grafana returned the correlated Loki log and Tempo error span, the Prometheus series for the 503 and the provisioned API dashboard. A deliberate DNS failure in an isolated queued load was also verified through the Loki worker event, matching Tempo extract span and Prometheus stage metric. Broader dashboard coverage is tracked in the implementation status.

Run `just local-down` to stop the stack while retaining volumes.

The collector configuration follows Grafana's [Alloy OTLP pipeline](https://grafana.com/docs/alloy/latest/collect/opentelemetry-to-lgtm-stack/) and [Loki OTLP ingestion](https://grafana.com/docs/loki/latest/send-data/alloy/examples/alloy-otel-logs/) guidance.

## Local database migrations

Use `docker compose -f deploy/local/compose.yaml run --build --rm migrate atlas` and then the same command with `reference`. Each database maintains its own Goose version history. The reference target also migrates River in `atlas_jobs`. The executable checks the connected database name before writing and applies only forward migrations. It is separate from the HTTP startup path.

To exercise fresh-volume startup after building the migration image, run `deploy/local/test-startup.sh`. It delays initialization in a disposable Compose project, runs both migrations, checks the resulting tables over TCP and removes only that project’s volumes. Local migrations and the API use the same fixture account. A separate API role needs `CONNECT` to both databases. In `atlas`, grant `USAGE` on `atlas_auth` and `SELECT` on `atlas_auth.reference_roles` for authorization.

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
docker compose -f deploy/local/compose.yaml run --rm -T --entrypoint /usr/local/bin/atlas-catalog-import migrate < catalog.json
docker compose -f deploy/local/compose.yaml run --rm -T --entrypoint /usr/local/bin/atlas-catalog-import migrate --apply --actor migration-fixture < catalog.json
```

A validation failure identifies legacy IDs and leaves the candidate catalog unchanged. Existing mappings are retained on repeat runs to preserve subsequent edits. The isolated seed rehearsal is documented in [Source inventory](../../docs/source-inventory.md).

## Reference catalog authorization

To enable sign-in, supply the Clerk development instance's public verification key as `CLERK_JWT_KEY`, its exact HTTPS issuer as `CLERK_ISSUER` and its browser publishable key as `VITE_CLERK_PUBLISHABLE_KEY`. Rebuild the web image and recreate the API with `just local-up`. Run both database migrations above. Grant the Clerk issuer and user ID a viewer role in the local `atlas_auth.reference_roles` table of the operational database for read access.

Open `http://127.0.0.1:18000/admin/reference/sources` and sign in. Compose defaults `ATLAS_WEB_ORIGIN` to the loopback ingress origin, including any `ATLAS_WEB_PORT` override. For localhost, use the configured ingress port in both the origin and browser URL. For example, set `ATLAS_WEB_PORT=18001` and `ATLAS_WEB_ORIGIN=http://localhost:18001` before running `just local-up`, then open `http://localhost:18001/admin/reference/sources`. The API compares the signed session's authorized party against that single origin. HTTP is allowed only in development for localhost, 127.0.0.1 or [::1]. All other origins and the Clerk issuer require HTTPS.

Atlas enforces its own permissions. Viewers may read the catalog. Ingestion and registry changes require higher roles. Production role assignments and key rotation need operator procedures.

The local Compose worker starts after the reference migration service completes. It uses a named artifact volume and configurable concurrency. The API and worker can be built and released separately. The default local stack serves the home page and keeps protected routes closed until sign-in is configured.

Each worker process uses two connection pools to the reference database. Downloads and version checks share a dedicated pool for provider advisory locks, so waits and long transfers leave connections available for River and stage updates. Both pools use the reference DSN's `pool_max_conns` limit (or the pgx default). Budget up to twice that limit per worker process. The provider pool opens connections on demand.

Reference operators can run **Check for updates** from the source catalog. The independent worker records HTTP availability and version comparisons against the validator saved with the installed load. Set `ATLAS_SOURCE_CHECK_INTERVAL_SECONDS` to enable scheduled checks in the isolated stack. An unset interval disables the schedule. The check observes the provider and does not submit a reload automatically.

The worker records an outstanding request before contacting a provider. On `provider_cooldown_record_failed` it briefly retries with the provider lock held. If the session closes without recording the result, the next lock owner applies the maximum supported Retry-After of 48 hours from recovery and logs `provider_cooldown_recovered`. This conservative delay affects only that provider and can also follow a worker crash during a successful request. Check reference database connectivity and write permissions. Do not clear an outstanding request merely to resume faster. Drain old workers before switching to the new protocol and run migration 00016 first.

For cooldown recovery, distinguish a provider response with a confirmed Retry-After from a lost response. Keep the full confirmed restriction in place. A `provider_cooldown_recovered` event indicates the outcome was unknown. Check the provider ID, worker shutdown logs and committed `provider_budgets.next_request_at` in the reference database. Keep that provider paused through the recovery deadline when in doubt. If an earlier restart is necessary, require independent provider confirmation of the safe retry time, owner approval and quiescent workers before a scoped budget correction. Preserve any longer confirmed restriction. Never send a test request to discover whether the restriction expired.
