# 0006 — OpenAPI contracts and code generation

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Approval** — Project owner confirmed prior acceptance in the functional parity assignment. The original decision date was not supplied.

## Context

The original client generates code from FastAPI runtime OpenAPI. Go needs one reproducible contract for both targets.

## Decision Drivers

Maintain compatible paths, payloads, operation IDs and generation across language boundaries.

## Considered Options

Runtime schema export couples generation to a running server. Handwritten clients duplicate types. A version-controlled specification is independently reviewable.

## Decision

Use a version-controlled OpenAPI specification. Generate TypeScript clients and Query hooks with Orval and use oapi-codegen for Go types and HTTP interfaces as part of the Go toolchain.

## Positive Consequences

Compatibility and generated changes can be reviewed together.

## Negative Consequences

Specifications and generators add maintenance and regeneration work.

## Risks and Mitigations

Check generated drift in CI. Test status codes, streaming media and events, request validation and error behavior. Preserve operation IDs relied on by clients.

## Implementation Constraints

Use `/api/v1/...` for business endpoints and preserve `GET /api/health`. Introduce a parallel URL version for approved breaking changes and retire it only after consumers migrate. Keep URL versions independent of release versions.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0020-api-versioning.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0024-react-frontend.md`
