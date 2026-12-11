# 0015 — Controlled deliverable release and WIP isolation

- **Status** — Accepted
- **Date** — 2026-12-10 (recorded)

## Context

Production files can be mistaken for official deliverables when the same file is visible to both audiences.

## Decision Drivers

Protect WIP and make approval and publication traceable to the exact content.

## Considered Options

Manual publication offers weak traceability. Automatic publication at creation bypasses review. Revision-specific approval and recorded release impose a review gate.

## Decision

Preserve WIP, Internal Review, Approved, Published and Superseded or Archived states. Retain rejected revisions with review notes and submit corrected work as a new revision. Publish only the approved snapshot to the designated corporate destination.

## Positive Consequences

Each release is attributable to an approval and exact revision.

## Negative Consequences

Revision tracking and snapshot retention add storage and workflow complexity.

## Risks and Mitigations

Enforce restrictions in storage, database and API. Record failures separately from success and reconcile uncertain publication outcomes before retrying.

## Implementation Constraints

Record project, deliverable, revision, checksum, approval and publishing identities and timestamps, destination identifiers, result and supersession linkage. Use least-privilege publication credentials.

## References

- [Architecture](../architecture.md)
- Original Project-Atlas at `d3d4764`, `docs/adr/0010-controlled-deliverable-release-and-wip-isolation.md`
