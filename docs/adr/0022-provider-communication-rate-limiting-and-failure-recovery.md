# 0022 — Provider communication, rate limiting and failure recovery

- **Status** — Accepted
- **Date** — 2026-12-11 (recorded)
- **Decision date** — 2026-12-11

## Context

Providers vary in availability, request budgets, authentication and support for bulk retrieval.

## Decision Drivers

Control network policy explicitly and verify acquisitions independently of transformation.

## Considered Options

Delegating retrieval entirely to GDAL couples provider failures and policy to spatial processing. Go-controlled acquisition gives Atlas a common policy boundary and leaves GDAL/OGR responsible for spatial work.

## Decision

Use native Go HTTP as the primary network acquisition mechanism for supported HTTP-based sources. Discover provider capabilities and enforce configurable request-rate and concurrency limits shared across workers. Apply connection and response timeouts, bounded retries with exponential backoff and jitter, respect for `Retry-After`, circuit breaking and cooldown. Propagate cancellation across requests, retries and waits.

Use pagination, partitioning, adaptive request sizing and resumable acquisition where supported. Verify acquisition completeness. ArcGIS capabilities may include object-ID batching, offset pagination or spatial partitioning. WFS capabilities may include pagination and geographic partitioning. Select strategies based on actual service support and restrictions.

### Failure classification

| Domain | Distinct failure categories |
| --- | --- |
| Transport | DNS resolution, connection timeout, connection refusal, connection reset, TLS failure, response timeout |
| Provider | Rate limiting, provider authentication failure, provider authorization failure, provider server error, invalid request, invalid response |
| Acquisition | Pagination failure, incomplete acquisition, invalid source configuration, local storage failure |
| Processing | Transformation failure, validation failure, database failure |
| Execution | Cancellation, deadline expiration |

Preserve sanitized original diagnostics, HTTP status and relevant provider error codes, request timing, retry information and execution context. Use this classification in [observability](0023-observability-structured-logging-and-distributed-tracing.md) and administrative diagnostics.

## Positive Consequences

Workers can enforce provider budgets and distinguish failures that call for different operational responses.

## Negative Consequences

Shared policy requires coordination and provider-specific capability testing.

## Risks and Mitigations

Honor provider restrictions. Repeated requests and scraping must never circumvent them. Lawful scraping may be evaluated for source discovery when documented APIs and stable download endpoints are unavailable. Supported adapters are the primary ingestion mechanism.

## Implementation Constraints

Provider policy defaults and checkpoint and resume mechanics remain [open](../open-decisions.md). Apply network and credential safeguards from [ADR 0026](0026-reference-administration-security-and-configuration-auditing.md).

## References

- [Independent workers](0007-independent-background-processing.md)
- [Acquisition artifacts](0020-geospatial-file-and-object-storage.md)
