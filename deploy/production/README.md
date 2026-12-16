# Atlas on Vultr

This runbook is for an authorized production operator. A release, deployment authorization, database change and traffic switch require separate decisions. No push changes the server. For the first Python cutover follow the [cutover plan](../../docs/cutover-runbook.md) alongside this procedure. Resolve the [release blockers](../../docs/release-readiness.md) first.

## Host prerequisites

- One approved Vultr application host running Docker Engine and Compose, plus the separate PostgreSQL/PostGIS host. Restrict port 5432 to authorized private clients. The database DNS name must match its certificate. Install the issuing CA as `/etc/atlas/postgres-ca.crt`, readable by container UID 65532. Prepare separate `atlas` and `reference` databases, least-privilege roles, [grants and restore rehearsal](../../docs/grants-rehearsal.md). Reserve capacity for two app slots, database connections, observability and large worker scratch files.
- Keep a clean, root-controlled checkout of the reviewed deployment tooling on the app host. Fetch the selected release tag and `origin/main` without checkout or force. Run commands at the repository root. Use Linux with Bash, flock, Git, OpenSSH, curl, jq, psql, Doppler, Cosign v3, and GitHub CLI with release and attestation verification support. Authenticate to GitHub and GHCR with read-only access to releases, attestations, Action runs and packages. Never run unreviewed PR code on this host.
- Restrict Docker access and administration to trusted operators. The app host is the sole production worker host. Prevent other environments from using production credentials or reaching its job queue. Back up artifact storage with the reference database. Keep production secrets out of the checkout, command arguments, logs and rendered Compose files.
- Install the approved public release signers file outside the checkout. Install a separate root-managed `/etc/atlas/deploy-owners` with a line `atlas-owner namespaces="atlas-deployment" ssh-ed25519 PUBLIC_KEY_BASE64` using the owner's independently verified SSH public key. Keep the private key off the host and unavailable to agents. Restrict approval writes and preserve history in off-host audit backups.

After explicit authorization, initialize the following on the app host once.

```bash
install -d -m 0700 /var/lib/atlas/{routes,approvals,history}
install -d -m 0755 /var/lib/atlas/assets
docker network create atlas-edge
docker network create atlas-telemetry
docker volume create atlas-worker-artifacts
```

The worker uses the external volume at `/var/lib/atlas-artifacts`. Confirm the mount is writable by UID 65532. Keep scratch space at `/tmp/atlas-work` on adequately sized container storage. Never remove volumes during rollbacks.

## Production Doppler configuration

Use distinct service-scoped production configs and read-only service tokens. The examples use `ATLAS_PROJECT` for the Doppler project name and sample config names. Select the appropriate identity before each command. Use no development defaults or local credentials.

| Config | Required settings |
| --- | --- |
| All four deployment actions | `ATLAS_ALLOWED_SIGNERS` absolute trusted release signer file path, `ATLAS_DB_HOST` private DNS name only, `ATLAS_CHECK_USER`, `ATLAS_CHECK_PASSWORD` for read-only schema verification |
| `prd_app` for stage and switch | `ATLAS_API_USER`, `ATLAS_API_PASSWORD` for the API's grants on both databases, `ATLAS_WEB_ORIGIN` public HTTPS origin, `CLERK_ISSUER`, `CLERK_JWT_KEY` public PEM with actual newlines. Match the release build's public Clerk key and authorize the production origin in Clerk. |
| `prd_migrate` | `ATLAS_MIGRATE_USER`, `ATLAS_MIGRATE_PASSWORD` for authorized schema upgrades only |
| `prd_worker` | `ATLAS_WORKER_USER`, `ATLAS_WORKER_PASSWORD` for reference only. Set the timeout, artifact and concurrency limits required by [worker.yaml](worker.yaml). Review [large load limits](../../docs/large-loads.md). Leave scheduled checks disabled during handoff. |
| `prd_edge` | `TRAEFIK_IMAGE` |
| `prd_observe` | `ALLOY_IMAGE`, `LOKI_IMAGE`, `PROMETHEUS_IMAGE`, `TEMPO_IMAGE`, `GRAFANA_IMAGE`, plus the retention, memory and Grafana bootstrap settings required by [observability.yaml](observability.yaml). Use a unique Grafana admin credential and an unused loopback port. |

Give the check role schema usage and SELECT on `public.atlas_goose_version` in both databases, plus visibility of every row in `atlas_etl.executions` (finished_at), `atlas_jobs.river_migration` (line and version) and `atlas_jobs.river_job` (state) in reference. Arrange default grants before first migration. The check uses no application role. Compose supplies TLS-verified pgx URLs for each service. The four Atlas image variables come only from the release verifier.

Pin third-party images to reviewed `repository@sha256:…` references compatible with the existing telemetry and Traefik configurations. Deploy these independent projects only after explicit approval. Validate the digest form before pulling.

```bash
for pair in prd_observe:observability prd_edge:edge; do
  stack=(doppler run --project "$ATLAS_PROJECT" --config "${pair%:*}" -- docker compose --env-file /dev/null -f "deploy/production/${pair#*:}.yaml")
  "${stack[@]}" config --images | grep -qvE '@sha256:[0-9a-f]{64}$' && exit 1
  "${stack[@]}" up -d --no-build
done
```

Point the authorized host-local Pangolin/Newt connector at `http://127.0.0.1:18000` behind the public TLS endpoint. A containerized connector needs access to host loopback or a separately reviewed private target. Do not expose collector endpoints or the Docker socket. Use a protected tunnel to Grafana. Traefik initially has no route. Keep Pangolin in maintenance during first cutover until the selected slot is ready and approved.

## Verify and approve each operation

Review the release notes, pull requests, verification results and compatibility with the active API, worker, River payloads, schema and rollback targets on a representative isolated restore. Require tested backups, an additive migration plan, owner approval and a maintenance window. A migration version check alone cannot establish compatibility. Use the successful protected `deploy.yml` authorization run on main for this exact version and full commit. Record its URL, approval evidence and operator in the change record.

Set `VERSION`, `SHA` and `RUN_ID` from that decision. Download the immutable manifest into a new private directory outside the checkout.

```bash
git fetch origin main:refs/remotes/origin/main "refs/tags/$VERSION:refs/tags/$VERSION"
work=$(mktemp -d)
gh release download "$VERSION" --repo MasTec-Geomatics/project-atlas-go -p release.json -D "$work"
manifest="$work/release.json"
```

For **each** action below, set `ACTION`, `SLOT` and `CONFIG` according to the table. Prepare the request on the app host.

```bash
args=("$ACTION" "$SLOT" "$VERSION" "$SHA" "$manifest" "$RUN_ID")
deploy/production/release.sh request "${args[@]}" > "$work/request"
```

Provide that file to the owner over the authenticated administration channel. The owner checks the action, slot, tag, SHA, SHA-256 of the independently downloaded release.json, run ID and previous route. Signing attests that compatibility, backup, authorization and the specific prerequisites below were checked. Never pre-sign a switch. On the owner's workstation only, with the approved public key file pointing to a private key held by the SSH agent, sign the exact request after review.

```bash
ssh-keygen -Y sign -f "$OWNER_PUBLIC_KEY" -n atlas-deployment request
```

Transfer only `request.sig` back securely. On the host, install the signature and execute that one approved action.

```bash
install -m 0600 "$work/request.sig" "/var/lib/atlas/approvals/$RUN_ID-$ACTION.sig"
doppler run --project "$ATLAS_PROJECT" --config "$CONFIG" -- deploy/production/release.sh execute "${args[@]}"
```

The script verifies the owner signature, approval run, signed release tag, immutable release asset, all four image signatures, provenance, SBOM attestations, digests and OCI labels before applying changes. Each run ID permits one execution per action. Failed attempts after reservation require a fresh run and approval. Archive `/var/lib/atlas/history/<run>-<action>` with the change record, including incomplete attempts.

| ACTION | SLOT | CONFIG | Order and prerequisites |
| --- | --- | --- | --- |
| `migrate` | `-` | `prd_migrate` | Only for approved changes. Freeze submission and drain workers first. Apply forward migrations for atlas, then reference including River. On partial failure keep maintenance active and reconcile both histories before retrying. |
| `stage` | inactive `blue` or `green` | `prd_app` | Choose blue for the first route. Verify all required Goose versions and River main migrations 1–8 for riverpgxv5 v0.51.2 from the selected commit. Start just the candidate pair. Check Docker health, version and frontend smoke results. Preserve the live pair. |
| `worker` | `-` | `prd_worker` | Independent change only after the worker handoff below. Recheck compatibility with both slots. |
| `switch` | staged slot | `prd_app` | Obtain the owner's separate switch signature after candidate checks. Recheck the pair against the signed digests and current schema. Replace both targets by one atomic route file rename. |

Keep the prior slot running. Both slots serve hashed chunks from the read-only shared assets directory. Keep assets for existing browser sessions through the rollback window. A same-name content mismatch blocks staging. Check the public origin, sign-in, role restrictions, direct navigation and one approved read. Observe Grafana for error rates, latency, worker queue age, failed loads, tracing and disk pressure over the agreed rollback window. Record observations and any incident decision. A post-switch failure can leave traffic on the candidate.

## Worker handoff and rollback

Freeze new submissions and schedules, drain or explicitly cancel outstanding jobs, verify publication outcomes and follow the [worker recovery procedure](../../docs/cutover-runbook.md#go-worker-downgrade-and-recovery). After approval stop the sole existing worker with `docker stop --timeout 45 atlas-production-worker`. Keep submissions frozen until replacement checks pass. The worker action refuses a running predecessor or nonterminal executions and River jobs. If work remains, verify the original stopped container against the signed digest and obtain owner approval to restart that same container with `docker start atlas-production-worker` before replacement. Never start workers per slot.

For Go traffic rollback select the retained release and slot, obtain a fresh protected authorization and sign **switch** for that pair after checking compatibility and readiness. No restaging is needed while the prior pair remains healthy. Independently evaluate worker recovery. Never reverse migrations automatically. For a first installation with no retained Go slot, keep or restore maintenance at Pangolin and use the [Python rollback plan](../../docs/cutover-runbook.md#rollback). Freeze further changes on an ambiguous route or deployment history until the live targets have been reconciled.
