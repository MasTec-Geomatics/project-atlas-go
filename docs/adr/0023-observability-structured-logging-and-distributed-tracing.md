# 0023 — Observability, structured logging and distributed tracing

- **Status** — Accepted
- **Date** — 2026-12-11 (recorded)
- **Decision date** — 2026-12-11

## Context

Asynchronous ingestion crosses the API, workers, external providers, storage, spatial tools and databases. Operators need to investigate a run and its effect on published data without host access.

## Decision Drivers

Make telemetry part of the initial application foundation and instrument every subsystem from its first implementation.

## Considered Options

Host logs alone require manual reconstruction across processes. An Atlas-native telemetry platform would duplicate investigation tooling. Centralized logs, metrics and traces provide correlated operational views.

## Decision

| Component | Responsibility |
| --- | --- |
| Go `log/slog` | Structured application logging |
| OpenTelemetry | Instrumentation and trace correlation |
| Grafana Alloy | Telemetry collection |
| Grafana Loki | Centralized log storage and querying |
| Prometheus | Metrics storage and querying |
| Grafana Tempo | Distributed tracing |
| Grafana | Visualization, investigation and alerting |

### Logs

Emit structured JSON with UTC timestamps, consistent severity and stable event names. Identify environment, service and application version. Correlate requests, jobs, runs, stages and distributed traces. Classify failures using [ADR 0022](0022-provider-communication-rate-limiting-and-failure-recovery.md) and attach sanitized diagnostics.

Include event-relevant provider, dataset and source identifiers, configuration revision, state or geographic scope, job and run IDs, stage, adapter, attempt, request or batch ID, HTTP status, provider error code, duration, retry delay, bytes transferred, features retrieved, failure category and trace ID. Keep high-cardinality fields such as job, run and trace IDs and URLs out of Loki labels. Redact credentials, authorization headers, signed URLs, connection strings, sensitive query parameters and other protected information before emission.

### Metrics

Measure API throughput, latency and errors. Track queue depth and oldest-job age, active workers and jobs, job success, failure, retry and cancellation rates, and stage duration. Collect provider latency, HTTP response categories, rate-limiting events, download throughput, artifact cache effectiveness and counts of acquired, validated and published features. Track database connection utilization and operation performance, dataset freshness, storage consumption and infrastructure resource utilization. Bound metric label cardinality.

### Traces

Propagate correlation context through asynchronous submission and worker execution. Trace API requests, job submission, worker execution, acquisition requests, artifact operations, GDAL subprocesses, database operations, validation and publication. Spans should identify where time was spent and where failures occurred.

### Dashboards and Atlas integration

Provision Grafana dashboards from version-controlled configuration covering ETL operations, provider health and availability, ingestion performance, workers and queues, API health, database health, infrastructure utilization, artifact storage and cache health, and dataset freshness and coverage.

Atlas administration shows current load and stage status, the execution timeline, failure category, human-readable explanation, sanitized technical diagnostics and configuration revision. It offers authorized retry, cancellation and supported resume controls, and links to correlated Grafana logs and traces. Grafana owns detailed investigation. Routine troubleshooting must work without SSH, downloading server logs or parsing raw logs.

## Positive Consequences

Operators can follow a run across process boundaries and compare provider, application and storage behavior over time.

## Negative Consequences

Telemetry has operating, security and storage costs.

## Risks and Mitigations

Monitor the telemetry stack itself. Restrict access, use secure transport where required, and make retention and resource limits configurable. A telemetry outage must leave ingestion integrity and successful publications intact.

## Implementation Constraints

Run observability independently of application releases with persistent telemetry storage and history across blue/green switches. Support Docker Compose and portability to a future approved Kubernetes deployment. Infrastructure exporters may be introduced where required. Exact exporters, physical topology, storage backends, retention, sampling, alerts, destinations, resource allocation, backups and disaster recovery remain [open](../open-decisions.md).

## References

- [Release strategy](0012-blue-green-deployment-strategy.md)
- [Administrative security](0026-reference-administration-security-and-configuration-auditing.md)
