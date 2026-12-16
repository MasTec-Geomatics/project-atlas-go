# 0026 — Reference administration, security and configuration auditing

- **Status** — Accepted
- **Date** — 2026-12-11 (recorded)
- **Decision date** — 2026-12-11

## Context

Web configuration changes affect network access, resource use and the provenance of published data.

## Decision Drivers

Provide maintainers with operational controls while enforcing least privilege and attribution.

## Considered Options

Manual server configuration limits access but makes routine updates harder to audit and operate. Web administration supports routine work when backed by server-side authorization and controlled capabilities.

## Decision

Enforce role-based access control on the server and least-privilege database access. Restrict source approval and retirement, provider policy changes, scheduling and access to diagnostic data. Use secret references for credentials and validate configuration safely. Record administrative audit events attributable to authorized users and retain historical source revisions for provenance. Editing or rolling back an active source preserves immutable configuration snapshots associated with existing runs.

Provide authorized provider, dataset and source management, inspection, sample extraction and configuration testing, revision comparison and rollback, job submission and cancellation, retry and supported resume, load history, source health, scheduling, publication inspection and correlated observability access.

## Positive Consequences

Maintainers can operate supported sources through the web while preserving evidence of which configuration and actor affected each run.

## Negative Consequences

Inspection and sample acquisition expose the same trust boundaries as a regular load and require comparable controls.

## Risks and Mitigations

Protect against SSRF, unsafe redirects, restricted destinations and DNS rebinding throughout outbound request handling. Bound artifact size and extraction, disallow unsafe archive paths and unauthorized filesystem access, and prevent command and SQL injection through constrained typed inputs and safe argument and SQL handling. Prevent credential disclosure and unauthorized configuration changes. Apply controls to discovery, testing and sample acquisition as well as ordinary runs.

## Implementation Constraints

The administrative role hierarchy, permission matrix, approval workflows, credential resolution and network egress enforcement remain [open](../open-decisions.md). Preserve individual QGIS roles under [ADR 0019](0019-read-only-reference-database-access.md). Its proposed amendment identifies when [ADR 0028](0028-centralized-identity-and-access-management.md) would govern delegated login management.

## Proposed amendment

On owner approval of [ADR 0028](0028-centralized-identity-and-access-management.md), the following change applies. Resolve the open administrative role model with explicit permissions, elevated reference reads and attributed changes. Source approval workflows and outbound controls remain separate.

## References

- [Atlas identity and application authorization](0016-identity-provider-and-application-authorization.md)
- [Configuration and secrets](0009-doppler-configuration-and-secrets-management.md)
- [Configuration-driven adapters](0021-configuration-driven-etl-and-provider-adapters.md)
