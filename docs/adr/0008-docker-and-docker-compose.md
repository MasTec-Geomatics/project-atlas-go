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

DigitalOcean Droplets are the current development and demo context. kind is future local testing. K3s is a candidate and production hosting and orchestration remain open.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0008-podman-pods-and-kubernetes-compatible-deployment.md`
