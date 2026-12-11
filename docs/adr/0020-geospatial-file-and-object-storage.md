# 0020 — Geospatial file and object storage

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Imagery, elevation and LiDAR assets have different access and storage needs from operational rows.

## Decision Drivers

Preserve metadata, footprints, version identity and WIP access boundaries.

## Considered Options

Database blobs tie large data to relational storage. Managed file or object storage allows asset-oriented access and retention.

## Decision

Keep large rasters, imagery and point clouds in file or object storage. Retain their location, provenance, footprint and metadata in PostgreSQL. Preserve COG as the reference elevation design.

## Positive Consequences

Assets and relational data can be managed independently.

## Negative Consequences

Metadata, access policy and asset versions can diverge.

## Risks and Mitigations

Validate asset references and access, preserve immutable or versioned release artifacts, and reconcile failures across storage and database boundaries.

## Implementation Constraints

Keep storage provider open. Verify CRS, datum, units and transformations. Use GDAL/OGR and PostGIS for their respective processing boundaries and PDAL where point-cloud requirements justify it.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0001-postgresql-postgis.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0017-reference-database.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0010-controlled-deliverable-release-and-wip-isolation.md`
