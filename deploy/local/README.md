# Local API and observability

Run `just local-up` from the repository root. The local API listens on `127.0.0.1:18080` and Grafana listens on `127.0.0.1:13000`. Grafana provisions Prometheus, Loki, Tempo and the Atlas API health dashboard. The Compose file defines local-only fixture credentials and environment overrides for ports, signal retention, memory budgets, trace sampling and metrics collection.

The API uses separate connections to `atlas` and `reference`. Check `GET /api/health` for process liveness and `GET /api/ready` for database connectivity. On an isolated stack, stop PostGIS briefly, call readiness and capture the `X-Request-ID` from the 503 response. In Grafana Explore, query Loki with `{service_name="atlas-api"} | request_id="<id>"`, open the corresponding `trace_id` in Tempo and check `atlas_http_requests_total{http_response_status_code="503"}` in Prometheus. Start PostGIS and verify readiness returns 200 again.

This exercise was run locally. Grafana returned the correlated Loki log and Tempo error span, the Prometheus series for the 503 and the provisioned API dashboard. These signals cover the current API. Worker and ingestion telemetry are tracked in the implementation status.

Run `just local-down` to stop the stack while retaining volumes.

The collector configuration follows Grafana's [Alloy OTLP pipeline](https://grafana.com/docs/alloy/latest/collect/opentelemetry-to-lgtm-stack/) and [Loki OTLP ingestion](https://grafana.com/docs/loki/latest/send-data/alloy/examples/alloy-otel-logs/) guidance.

## Local database migrations

Use `docker compose -f deploy/local/compose.yaml run --build --rm migrate atlas` and then the same command with `reference`. Each database maintains its own Goose version history. The reference target also migrates River in `atlas_jobs`. The executable checks the connected database name before writing and applies only forward migrations. It is separate from the HTTP startup path.
