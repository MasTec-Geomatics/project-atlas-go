# 0010 — Native dependency management and Just

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Amended** — 2026-12-14 by [ADR 0027](0027-agent-development.md) for runtime provisioning and formatting

## Context

The monorepo has distinct Go and frontend workspaces.

## Decision Drivers

Use component-native lock and version information with repeatable checks in IDEs and CI.

## Considered Options

A root orchestration or runtime manager centralizes tooling but adds installation and coupling. Component tooling leaves root automation small.

## Decision

Use Go Modules in `api/`, Bun and the applicable Node.js runtime in `web/`, uv for approved Python components and Cargo for approved Rust components. Use Just for cross-component entry points.

## Positive Consequences

Each IDE and CI job can invoke the same component checks.

## Negative Consequences

Toolchain versions and setup documentation must be maintained per component.

## Risks and Mitigations

Commit applicable manifests and lockfiles. Review dependencies for purpose and obtain approval before adding them.

## Implementation Constraints

Scope gofumpt, goimports and golangci-lint to Go. Scope Vite+ and component CSS checks to the frontend. Use Git and GitHub CLI. Use mise for runtime and tool provisioning under ADR 0027. Exclude Jujutsu, Podman and repository-wide dependency managers.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0016-python-tooling.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0024-react-frontend.md`
