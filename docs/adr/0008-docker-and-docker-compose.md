# 0008 — Docker and Docker Compose

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

The original ADR selected Podman pods. The local reference repository includes a Compose file for PostGIS.

## Decision Drivers

Use portable container images and independent process lifecycles.

## Considered Options

Podman pods share a network namespace. Compose runs independent services on defined networks. Kubernetes adds orchestration and administrative cost.

## Decision

Use Docker and Docker Compose for local infrastructure and initial deployments. Use GitHub Actions for CI/CD and GHCR for release images.

## Positive Consequences

Component images can be built and released independently.

## Negative Consequences

Compose leaves host availability and release coordination to operations.

## Risks and Mitigations

Keep persistent data outside application container lifecycles and document network, backup and restore boundaries before deployment.

## Implementation Constraints

DigitalOcean Droplets are the current development and demo context. kind is future local testing. K3s remains a future option. The owner selected Vultr for initial Go deployment preparation, using one Compose application host and a separate PostgreSQL/PostGIS host. Provisioning and cutover require explicit approval.

The [release workflow](../releases.md) coordinates independently built API, web, worker and migration images under a trusted owner-signed SemVer tag. Publish only after verification, with digest-pinned GHCR references, keyless image signatures and attested provenance and SBOMs. Main branch integration never deploys to production.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0008-podman-pods-and-kubernetes-compatible-deployment.md`
