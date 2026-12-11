# 0011 — Traefik ingress and same-origin routing

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

The original application uses same-origin API paths, including through the development proxy.

## Decision Drivers

Maintain stable browser URLs and switch release traffic at ingress.

## Considered Options

Separate frontend and API origins require CORS and more cross-origin configuration. A shared reverse proxy centralizes the routing boundary.

## Decision

Use Traefik to route `/api/*` to the API and app routes to the frontend under one browser origin. Preserve relative URLs and the frontend development proxy.

## Positive Consequences

Application endpoints remain stable across deployments.

## Negative Consequences

Routing errors affect both components and can break API streams.

## Risks and Mitigations

Test direct navigation, API routing, forwarding of streaming responses and release switching.

## Implementation Constraints

Pangolin and Newt provide authorized external demo access ahead of Traefik. Application behavior and core routing remain portable across providers and gateways.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0013-same-origin-reverse-proxy.md`
