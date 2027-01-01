# Federal verification handoff · 1 January 2027

This is a work-in-progress backup from main at d1ed8b9. No deployment or merge is implied. Read [the cumulative results](federal-loader-checks.md#verification-checkpoint-on-1-january-2027) and AGENTS.md before continuing. The [execution ledger](../research/reports/federal-executions-2027-01-01.csv) covers the isolated worker through execution 506. Execution 507 resumed Minnesota wetlands after storage reclamation. Check the server for later results.

## Restore a workstation

1. Restore access to the GitHub account, 1Password vault and Vultr console, including MFA recovery. Keep SSH private keys, personal configuration, Doppler credentials and Codex sessions outside Git. The old workstation used the 1Password SSH agent for the Vultr key. Restore the GitHub signing key and configure Git signing separately.
2. Clone the backup and install [Codex CLI](https://developers.openai.com/codex/cli/) on the workstation. Sign in and start a new session from the repository. The Git history and these notes carry the project context. Local conversation history is separate.

```sh
git clone -b fix/federal-load-verification https://github.com/MasTec-Geomatics/project-atlas-go.git
cd project-atlas-go
git config core.hooksPath .githooks
codex
```

3. Enable the 1Password SSH agent, set SSH_AUTH_SOCK for the new OS and export the matching Vultr **public** key to ~/.ssh/vultr.pub. Get the instance address from the Vultr console. If the outbound IPv4 changed, restrict SSH ingress to the new trusted /32 in the Vultr firewall. Verify the host key fingerprint against the console before accepting it. The console command for the Ed25519 fingerprint is `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. The existing administrative account is root. Keep agent forwarding disabled.

```sshconfig
Host atlas-research
    HostName REPLACE_WITH_INSTANCE_ADDRESS
    User root
    IdentityFile ~/.ssh/vultr.pub
    IdentitiesOnly yes
    ForwardAgent no
```

4. Check status before submitting any work. The server runs independently of the workstation. Keep provider downloads, builds and data processing there. Do not expose Postgres or copy the worker environment into the clone.

```sh
ssh atlas-research 'cd /opt/atlas-research && ./check-progress'
ssh atlas-research 'systemctl is-active atlas-federal-continuation; docker inspect -f "{{.State.Status}}" atlas-research-worker-1'
ssh atlas-research 'journalctl -u atlas-federal-continuation -n 10 --no-pager'
```

For an optional remote Codex CLI session, use a separate unprivileged account and checkout. Avoid giving that account Docker or worker secret access. See [headless login](https://developers.openai.com/codex/auth/). Codex is separate from the Atlas worker.

## Evidence and cleanup

The [research scripts](../research/tests/isolated/) are a snapshot for the existing isolated host at /opt/atlas-research. They rely on the existing Compose stack, seeded registry, host seeds.json, TLS and secrets. This is not a server image. Never use these maintenance commands against a shared or production database.

The controller checks disk space every two minutes, stops the worker below 14 GiB and avoids new submissions below 26 GiB after cleanup. The transient systemd unit needs restarting after a reboot. Inspect failures and storage before restarting. The worker runs one job at a time. The controller skips sources with unresolved failures. Investigate them before resubmitting. Never start a second controller.

After each idle reconciliation, release.py compares each retained state count to the ledger, execution identity and publication metadata under database locks. It truncates only the listed disposable tables in one transaction, preserving state boundaries, schema, indexes and audit history. A repeated pass on empty tables is safe. A mismatch blocks cleanup. The worker separately prunes unused downloads on its cleanup cycle. Large temporary files can still exhaust storage during a single job.

For a manual check on the idle research host, run `python3 release.py` without arguments to roll back. The controller uses `--apply` to commit. Do not remove the ledger. It records the validated results after the rows are released.

To resume a stopped controller on the server after resolving the stop condition, verify the hostname, available space, queue and previous unit status first.

```sh
cd /opt/atlas-research
docker start atlas-research-worker-1
systemd-run --unit=atlas-federal-continuation -p WorkingDirectory=/opt/atlas-research -p MemoryMax=150M -p CPUQuota=15% /usr/bin/python3 -u continue.py
```

To update the report from the workstation, retrieve the compact ledger after checking progress. Preserve dated snapshots and review the updated totals and narrative before committing.

```sh
ledger=$(mktemp)
ssh atlas-research 'cat /var/lib/atlas-verification/runs.csv' > "$ledger" &&
python3 -B research/tests/isolated/report.py "$ledger"
```

The separate release work is on chore/release-management. The original untracked research directory matches the research tree at 41ce415 on main. The historical configuration commit is on chore/agentic-development. No stacked pull requests are needed.
