# 0020 — Geospatial file and object storage

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)
- **Amended** — 2026-12-11 (project owner approval in the ETL architecture brief)

## Context

Imagery, elevation and LiDAR assets have different access and storage needs from operational rows.

## Decision Drivers

Preserve metadata, footprints, version identity and WIP access boundaries.

## Considered Options

Database blobs tie large data to relational storage. Managed file or object storage allows asset-oriented access and retention.

## Decision

Keep large rasters, imagery and point clouds in file or object storage. Retain their location, provenance, footprint and metadata in PostgreSQL. Preserve COG as the reference elevation design.

Persist acquisition artifacts independently of worker lifetimes. Reuse verified artifacts and support resumable acquisition when the provider and transfer mechanism allow it. Each artifact manifest records content checksums, source revision identifiers, provider version identifiers where available, acquisition timestamps and geographic coverage. Verify completeness separately from checksum integrity. Acquire a national dataset once per effective source version and reuse it across state jobs when technically and legally appropriate.

## Positive Consequences

Assets and relational data can be managed independently.

## Negative Consequences

Metadata, access policy and asset versions can diverge.

## Risks and Mitigations

Validate asset references and access, preserve immutable or versioned release artifacts, and reconcile failures across storage and database boundaries. Restrict artifact access and honor source licensing for storage, reuse and redistribution. Manage capacity and configurable retention. Clean up only after verifying artifacts are unreferenced, including by active work or resumable transfers. Retain publication provenance independently of artifact expiration.

## Implementation Constraints

Physical storage provider, artifact organization, cache capacity, retention durations and lifecycle policies remain [open](../open-decisions.md). Verify CRS, datum, units and transformations. Use GDAL/OGR and PostGIS for their respective processing boundaries and PDAL where point-cloud requirements justify it.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0001-postgresql-postgis.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0017-reference-database.md`
- Original Project-Atlas at `d3d4764`, `docs/adr/0010-controlled-deliverable-release-and-wip-isolation.md`
