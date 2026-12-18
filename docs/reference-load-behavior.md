# Reference load validation and recovery

The [application permissions](application-rbac.md) for submission, cancellation and status are `submit_loads`, `cancel_loads` and `view_reference`, respectively. The reference API preserves the Python batch ordering and mode rules. See [ADR 0007](adr/0007-independent-background-processing.md) and [ADR 0018](adr/0018-reference-data-ingestion-and-transactional-publication.md) for worker ownership and publication.

## Submission

`POST /api/v1/reference/loads` accepts a JSON array of up to 10,000 selections within 4 MiB. Each needs a catalog layer and uppercase state code. Omit `federal_only` for the normal selection, which prefers enabled state-specific definitions. Set it to true for federal definitions only. Omit `expected_publication_id` for a manual load. Send the exact positive decimal publication ID as a string for a conditional refresh. Neither optional property accepts explicit null.

Atlas decodes every entry first. If an entry has an invalid type, an explicit null option, or a missing or empty layer or state, the response lists only invalid entries by position. Conflict detection and source selection run only after all entries pass this step.

Identical pairs collapse into the first occurrence. Conflicting modes or publication IDs reject the batch. The response groups conflicts first, then invalid or unsupported selections in input order. If the plan is valid, Atlas reports already active pairs in input order. Concurrent changes can still produce a conflict during transactional submission. The whole batch rolls back on a conflict.

The Go contract returns HTTP 422 with a string array in `detail`, including for malformed JSON. FastAPI may instead return structured validation objects. Go uses strict JSON booleans and preserves the catalog allowlist for HTTPS endpoints. A successful HTTP 202 lists accepted selections and does not imply that publication has completed.

## Cancellation and failure

`POST /api/v1/reference/loads/{run_id}/cancel` returns HTTP 202 with JSON null on acceptance. Unknown IDs return 404 and terminal runs, including a previously canceled run, return 409. A malformed numeric path returns 400 from the generated Chi router. Publication and cancellation serialize on the execution row. If publication wins, the successful result remains authoritative.

Load errors use fixed guidance and stable category codes. Correlate the run ID with the worker's `run_id` and `trace_id` fields. Review provider access, disk capacity, archive limits, fields and geometry as indicated. Unknown stored diagnostics use generic guidance to avoid disclosing SQL, local paths or provider responses.

For a federal ArcGIS request, Atlas filters counts, IDs and feature batches by the state envelope before clipping to the outline. A confirmed zero count and explicit empty ID list on a single source finish successfully with zero rows loaded. No replacement is published. A missing ID list or an empty component in a multi-source layer blocks publication.

The worker stops retrying deterministic acquisition failures, exhausted rate limits and fixed size or dataset selection failures. Correlate the UI run number with `reference_stage_finished` and `reference_acquisition_failed`. The latter includes the attempt, HTTP and provider codes and retry delay in milliseconds. A zero status means no HTTP status was recorded. See [live checks](federal-loader-checks.md) for scope and provider limitations.

## Recovery evidence

Run `just api-unit` and `just test-integration` using the isolated workflow. The suite exercises a stalled HTTP response, a Linux FIFO blocking GDAL, PostGIS advisory and DDL waits, aborted staging, status write failure, River restart, and replay of failure handling after a committed transaction. The last test simulates a lost acknowledgement by invoking the recovery path against a committed River job. It does not disconnect a production database or require a network fault proxy.

## Manage source definitions in the browser

Open **Reference Loaders → Sources** at `/admin/reference/sources`. Source maintainers can add multiple definitions from this page.

1. Choose **Import sources**. Use the built-in template, paste a JSON array or upload a JSON file. Replace the sample URL with a credential-free HTTPS URL on a registered provider host. Check the state, enabled and heavy settings. The template starts disabled.
2. Choose **Preview import**. This checks configuration and provider registration without downloading data or saving sources. Use **Check Link** in the source editor for provider inspection.
3. Correct the JSON in the drawer or remove problematic rows. Preview again after edits. An invalid row or a conflict blocks the batch. Exact matches are skipped. Definitions with the same layer, state, URL, source layer and file but different settings conflict. Use the existing source editor for deliberate changes. Publication names must also avoid collisions with state views.
4. Choose **Confirm import**. Atlas rechecks the new entries and saves them together under your signed-in identity.
5. To download and publish data, return to **Reference Loaders**, select the desired layers and states, and choose **Load**.

**If confirmation is interrupted**, preview again and reconcile the submitted definitions with the current catalog before retrying. Clear the state filter to see every source. Check for edits to existing entries, including changed URLs. A preview shows the catalog as it stands now. It cannot establish whether the interrupted request committed. If everything is present, close the drawer. Retry only entries you have verified are missing.

**Export visible** downloads the editable definitions as JSON. Clear the state filter first for the full catalog. With a state selected, the export includes federal sources and that state's sources. IDs, revision history, provider policies and published datasets are excluded. The destination must already have matching registered providers.

The web import accepts up to 500 definitions per batch, 4 MiB per request and 128 KiB per encoded definition. Split larger exports before importing. The API uses `POST /api/v1/reference/sources/import` with a `sources` array of `SourceCreate` definitions and an explicit `apply` boolean. Both preview and apply require source maintenance permission.
