# 0010 — Native dependency management and Just

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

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

Scope gofmt, goimports and golangci-lint to Go. Scope Vite+ and component CSS checks to the frontend. Use Git and GitHub CLI. Exclude Jujutsu, Podman, mise and root runtime or monorepo managers.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0016-python-tooling.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0024-react-frontend.md`
