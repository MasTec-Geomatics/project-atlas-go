# 0003 — React and TypeScript frontend

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

The original client has already moved from Vue to React with strict TypeScript.

## Decision Drivers

Preserve workflows, typed routes and client contracts while changing the backend.

## Considered Options

Retaining React preserves the established UI model. Returning to Vue or replacing the UI stack adds migration work.

## Decision

Preserve React, TypeScript, Mantine, Tabler Icons, CSS Modules, TanStack Router, Query, Table and Form, Zod, Orval, MapLibre GL JS via react-map-gl, Bun, Vite+, Vitest and Testing Library. Preserve Zustand for shared browser-only state when needed and Potree for future point-cloud viewing.

## Positive Consequences

Client generation and established UI conventions remain usable.

## Negative Consequences

Maps and point clouds require separate performance and accessibility work.

## Risks and Mitigations

Keep API state in Query and test frontend behavior at its public interfaces. Validate viewer integration with representative assets.

## Implementation Constraints

Use file-based routing, plain HTML tables with TanStack Table logic and CSS Modules, same-origin API requests, USGS National Map basemaps with attribution and EPSG:4326 GeoJSON. The original manifest verifies the listed active tools, including Table v9 and Vite+-bundled Vitest. Zustand and Potree are absent from that manifest and enter when needed.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0024-react-frontend.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0003-vue-frontend.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0011-web-maps.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0005-potree-point-clouds.md`
