# Reference load validation and recovery

The reference operations require the Atlas load operator permission. Readers can see status. The reference API preserves the Python batch ordering and mode rules. See [ADR 0007](adr/0007-independent-background-processing.md) and [ADR 0018](adr/0018-reference-data-ingestion-and-transactional-publication.md) for worker ownership and publication.

## Submission

`POST /api/v1/reference/loads` accepts a JSON array of up to 10,000 selections within 4 MiB. Each needs a catalog layer and uppercase state code. Omit `federal_only` for the normal selection, which prefers enabled state-specific definitions. Set it to true for federal definitions only. Omit `expected_publication_id` for a manual load. Send the exact positive decimal publication ID as a string for a conditional refresh. Neither optional property accepts explicit null.

Atlas decodes every entry first. If an entry has an invalid type, an explicit null option, or a missing or empty layer or state, the response lists only invalid entries by position. Conflict detection and source selection run only after all entries pass this step.

Identical pairs collapse into the first occurrence. Conflicting modes or publication IDs reject the batch. The response groups conflicts first, then invalid or unsupported selections in input order. If the plan is valid, Atlas reports already active pairs in input order. Concurrent changes can still produce a conflict during transactional submission. The whole batch rolls back on a conflict.

The Go contract returns HTTP 422 with a string array in `detail`, including for malformed JSON. FastAPI may instead return structured validation objects. Go uses strict JSON booleans and preserves the catalog allowlist for HTTPS endpoints. A successful HTTP 202 lists accepted selections and does not imply that publication has completed.

## Cancellation and failure

`POST /api/v1/reference/loads/{run_id}/cancel` returns HTTP 202 with JSON null on acceptance. Unknown IDs return 404 and terminal runs, including a previously canceled run, return 409. A malformed numeric path returns 400 from the generated Chi router. Publication and cancellation serialize on the execution row. If publication wins, the successful result remains authoritative.

Load errors use fixed guidance and stable category codes. Correlate the run ID with the worker's `run_id` and `trace_id` fields. Review provider access, disk capacity, archive limits, fields and geometry as indicated. Unknown stored diagnostics use generic guidance to avoid disclosing SQL, local paths or provider responses.

## Recovery evidence

Run `just api-unit` and `just test-integration` using the isolated workflow. The suite exercises a stalled HTTP response, a Linux FIFO blocking GDAL, PostGIS advisory and DDL waits, aborted staging, status write failure, River restart, and replay of failure handling after a committed transaction. The last test simulates a lost acknowledgement by invoking the recovery path against a committed River job. It does not disconnect a production database or require a network fault proxy.
