# 0024 — Dataset validation and schema management

- **Status** — Accepted
- **Date** — 2026-12-11 (recorded)
- **Decision date** — 2026-12-11

## Context

Provider formats, schemas and coverage can change independently of Atlas releases.

## Decision Drivers

Protect published slices from incomplete acquisitions, incompatible changes and invalid geometry.

## Considered Options

Unconditional replacement can silently publish degraded data. Mandatory normalization for every dataset can discard useful provider attributes. Explicit gates and selectable publication strategies support both needs.

## Decision

Require a recorded validation gate before publication. Verify acquisition completeness, source format, source schema, CRS, geometry, geographic coverage, field compatibility, feature counts, duplicates, provenance and licensing. Detect unexpected schema changes and suspicious coverage reductions. Verify a zero-feature response is legitimate before allowing it to replace published data. Preserve the previous committed slice on failed validation.

Support source-native publication that retains supported provider attributes and normalized publication that maps them into a defined logical dataset schema. Expose supported mappings, filters, type conversions and validation rules as typed configuration. Exclude arbitrary executable scripts, shell commands and unrestricted SQL from ordinary source configuration.

## Positive Consequences

Operators can identify provider changes before they affect readers and preserve useful source detail where appropriate.

## Negative Consequences

Validation requires dataset baselines and can delay publication when provider changes need investigation.

## Risks and Mitigations

Record evidence for the validation decision and link it to the exact inputs and published outcome. Apply the same gate for manual and scheduled loads.

## Implementation Constraints

Canonical schemas, schema evolution, field type conflicts, repair policies, thresholds, warnings versus blocking rules and exceptional publication approvals remain [open](../open-decisions.md).

## References

- [Transactional publication](0018-reference-data-ingestion-and-transactional-publication.md)
- [Configuration contracts](0021-configuration-driven-etl-and-provider-adapters.md)
