# 0021 — Configuration-driven ETL and provider adapters

- **Status** — Accepted
- **Date** — 2026-12-11 (recorded)
- **Decision date** — 2026-12-11

## Context

A registry spanning the contiguous United States must accommodate many distributions without coupling each dataset to its own loader.

## Decision Drivers

Reuse acquisition behavior across providers and keep source changes manageable through the web.

## Considered Options

Per-dataset loaders duplicate acquisition and recovery logic. A monolithic loader centralizes that logic but couples unrelated protocols and transformations. Composable stages isolate those changes behind explicit contracts.

## Decision

Store source definitions in the database as typed, validated adapter configuration. Reuse provider adapters across datasets and separate protocol-specific acquisition from geospatial processing. Compose stages using the contracts in [ADR 0018](0018-reference-data-ingestion-and-transactional-publication.md). Evolve adapters without rewriting unrelated ingestion components.

Authorized administrators configure provider and dataset association, geographic coverage, endpoints, retrieval adapter and format, archive and internal layer selection, geographic and attribute filters, field selection and mapping, supported type conversions, geometry and clipping, acquisition and validation policies, enablement, scheduling, licensing and attribution. Support source inspection, metadata discovery, sample acquisition, configuration validation and revision rollback under [ADR 0026](0026-reference-administration-security-and-configuration-auditing.md).

## Positive Consequences

New distributions can reuse existing capabilities. Code changes are primarily for new acquisition protocols, transformations or application behavior.

## Negative Consequences

Configuration and adapter contracts require compatibility and validation as capabilities evolve.

## Risks and Mitigations

Keep packages shallow and introduce abstractions where real reuse warrants them. Enforce adapter-supported settings and the execution snapshot boundary.

## Implementation Constraints

Candidate adapter capabilities include direct HTTP downloads, ArcGIS REST, OGC WFS, managed file shares including GoAnywhere, STAC discovery, manual import and additional supported retrieval mechanisms. Initial coverage and implementation order remain [open](../open-decisions.md).

## References

- [Reference registry](0017-reference-database-architecture.md)
- [Provider communication](0022-provider-communication-rate-limiting-and-failure-recovery.md)
