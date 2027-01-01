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

For a federal ArcGIS request, Atlas filters counts, IDs and feature batches by the state envelope before clipping to the outline. A confirmed zero count and explicit empty ID list on a single source finish successfully with zero rows loaded. A nonempty set of valid federal features entirely removed by exact clipping also leaves the previous slice untouched. Empty staging and invalid geometries still fail. No replacement is published. A missing ID list or an empty component in a multi-source layer blocks publication.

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

## Federal source corrections

Use **Reference Sources** to preview the disabled definitions. Import creates sources and preserves existing revisions. It does not switch active routes. Review the [pilot evidence](federal-loader-checks.md), vintage, rights, attribution and downstream columns before enabling any replacement.

| Package | Layers | Provider hosts |
| --- | --- | --- |
| [Federal proposals](../research/exports/atlas-sources/federal.json) | Faults, transmission, power plants and retail territories. The file also includes a separate school district proposal. | earthquake.usgs.gov, services3.arcgis.com, www.eia.gov, www2.census.gov |
| [Additional corrections](../research/federal/corrections.json) | Flowlines and waterbodies via quarterly 3DHP services, solar plants via USPVDB Shapefile, flood hazards via projected NFHL fields, FAA Class Airspace in pages of 20 IDs | 3dhp.nationalmap.gov, energy.usgs.gov, hazards.fema.gov, services6.arcgis.com |

1. Match each HTTPS host to one approved provider. Preserve its allowlist and rate limits. Quarterly 3DHP is a different release series from annual CONUS archives. Keep the annual definitions for reproducible snapshot work. Verify the solar archive edition on refresh.
2. The FEMA proposal requests geometry separately and excludes the computed area and length columns that cannot be staged. Review topology changes before enabling repair. Set the Boolean `fema_nfhl_make_valid` to `true` in the FEMA provider's `request_policy` only after approval. This is a separate provider setting, absent by default. The worker reads the pinned policy at execution time. It applies GDAL `-makevalid` only to ArcGIS queries at `https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/28/query`, including any other revisions using that same provider and endpoint. It cannot resolve field conflicts in an old wildcard query. The transform record shows whether the option was requested. Normal geometry validation and transactional publication remain mandatory.
3. The Class Airspace service returned a self-intersecting polygon (OBJECTID 4686) for DC and Delaware. After reviewing topology changes, enable `faa_class_airspace_make_valid` in the FAA provider's `request_policy` for GDAL repair on the exact Class Airspace layer 0 query endpoint. Other FAA layers are unaffected. The smaller page size comes from the new source definition.
4. The USPVDB 4.0 archive dated 14 April 2026 contains four self-intersecting polygons in FL, NV and OR. Review the topology changes before setting `uspvdb_make_valid` in the USGS energy provider policy. This option applies only to the national USPVDB Shapefile endpoint. For the exact single-state `p_state` filter, the worker accepts zero rows only after a full scan finds all other jurisdictions with valid state codes and no matching code. The April edition has no ND record. The worker preserves any prior slice.
5. USFWS proposed critical habitat in Florida produced a 57,460,637-byte GeoJSON feature. The optional provider setting `usfws_habitat_large_features` permits staging records under 64 MiB on the designated and proposed USFWS Critical Habitat polygon endpoints (layers 0 and 2) only. The separate `arcgis_large_feature_endpoints` list permits the same bounded size for exact query URLs, including FEMA layer 28 in the research configuration. Unlisted layers without a provider exception retain the 16 MiB limit. Account for decoding memory and PostGIS geometry processing when sizing the worker. No feature is simplified or split.
6. `arcgis_make_valid_endpoints` selects individual ArcGIS query URLs for GDAL geometry repair. Both endpoint lists match the full URL before the query string. No host or layer wildcards apply. The [verification policies](../research/federal/verification-policies.json) cover observed issues in specific source revisions. Review topology changes and provider request spacing before applying equivalent settings. Source imports alone leave provider policies unchanged.
7. Use a worker containing this change before running the correction. Load the state boundary first. Disable the superseded definition before enabling its replacement. Run one manual pilot and reconcile coverage, attributes and geometry with the intended release before scheduling. Provider resets and oversized habitat responses may still interrupt loads.
8. To roll back, disable the replacement and remove the repair flag or set it to false for future submissions. Verify the prior source is suitable before restoring it. Changing a source or policy does not revert a committed publication.

### State coverage and soil identifiers

An empty spatial prefilter on a Shapefile without attribute filters triggers a second read without the envelope, under the same byte bound. The exact PostGIS clip can then distinguish an empty source from valid features outside the state. Alabama and DC had no overlapping USGS quaternary faults in the tested archive.

The USDA SDMWGS84Geographic WFS layer `mapunitpoly` reuses a GML identifier for multiple polygons of one map unit. The worker validates the polygon key `mupolygonkey` and uses it for deduplication across partitions. The verification policy enables GDAL geometry repair with `soil_polygons_make_valid` only for this endpoint and layer. Publication still validates the repaired geometries. Other WFS layers retain GML identifier checks. A missing or duplicate polygon key within a response fails acquisition. Inconsistent copies across partitions still block publication.
