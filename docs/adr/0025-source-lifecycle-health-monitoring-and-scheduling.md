# 0025 — Source lifecycle, health monitoring and scheduling

- **Status** — Accepted
- **Date** — 2026-12-11 (recorded)
- **Decision date** — 2026-12-11

## Context

A source may be unreachable while its installed dataset remains usable. Changes to retrieval settings can also make earlier version checks incomparable.

## Decision Drivers

Give maintainers a controlled lifecycle and separate monitoring from publication.

## Considered Options

Manual checks alone limit operational coverage. Automatic ingestion on every version observation can publish unintended changes. Configurable schedules with explicit refresh authorization support both monitoring and controlled publication.

## Decision

Support drafts, metadata inspection, sample acquisition, configuration validation, approval, enablement, disablement, revision, retirement and historical configuration access. Track configuration lifecycle, provider availability, source version, acquisition health, installed version, dataset freshness and publication status independently. An unavailable provider does not by itself invalidate installed data.

Support configurable schedules for provider availability, source version, metadata and schema checks, and dataset refreshes. Version checks may initiate ingestion only through an appropriate refresh policy enabled by an authorized administrator. Preserve manual refresh and use the same validation, provider limits, provenance and publication requirements for scheduled and manual work.

## Positive Consequences

Operators can distinguish upstream instability from stale data and publication failures.

## Negative Consequences

Even read-only checks consume provider budgets and require scheduling coordination.

## Risks and Mitigations

Associate observations with effective retrieval settings and load mode. Compare like settings and installed versions, keeping older or unverified observations from superseding current results. Keep the latest verified outcome for each load mode visible independently.

## Implementation Constraints

Intervals, stale-data thresholds, automatic refresh defaults, lifecycle state enumerations and schedule execution semantics remain [open](../open-decisions.md).

## References

- [Provider policy](0022-provider-communication-rate-limiting-and-failure-recovery.md)
- [Administrative authorization](0026-reference-administration-security-and-configuration-auditing.md)
