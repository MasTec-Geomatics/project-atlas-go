# 0009 — Doppler configuration and secrets management

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

API, workers and deployment tooling will need different secrets and environment settings.

## Decision Drivers

Isolate environment credentials and avoid credential material in code, artifacts and browser builds.

## Considered Options

Local environment files simplify development but require separate secret distribution. Central configuration supports per-environment policy and rotation.

## Decision

Use Doppler to supply environment-specific configuration and secrets at runtime. Validate required settings at process startup.

## Positive Consequences

Configuration and rotation have a consistent ownership boundary.

## Negative Consequences

Runtime provisioning depends on authorized access and correct environment mapping.

## Risks and Mitigations

Scope service credentials to the environment and component. Redact secrets in errors and logs. Expose only public settings to browser builds.

## Implementation Constraints

Keep application configuration environment-driven and keep secret material out of generated files, image layers and repository history.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0014-backend-core-conventions.md`
