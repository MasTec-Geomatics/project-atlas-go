# Mississippi worker pilots · 30 December 2026

The [results by layer](checks.csv) cover the 15 [disabled proposals](../../exports/atlas-sources/MS.json) based on `acdb44d` with the water well correction below. These trials concern the import package only. The [197-record disposition review](../../reports/ms-dispositions.md) includes additional leads and holds. Keep the [acquisition plan](../../reports/ms-acquisition-plan.md) and its use restrictions in force.

| Scope | Definitions | Published rows |
| --- | ---: | ---: |
| Complete archives without clipping | 6 | 309,516 |
| Complete archives with clipping | 2 | 3,360 |
| Complete service queries without repair | 6 | 385,164 |
| Complete first-division query with opt-in repair on replay | 1 | 49,865 |

All 15 definitions published data. The original well predicate failed on missing geometry. The results use the corrected predicate. The full trials published 747,905 rows across 15 layers. Roads and first divisions used the complete downloaded artifacts on replay. The first-division run requires explicit repair approval to reproduce. No proposal is enabled.

## How to interpret the results

The pilot enabled each definition only inside a disposable Atlas registry with PostgreSQL 18 and PostGIS 3.6. One worker processed one job at a time. Each published row had a valid, nonempty geometry in SRID 4326 and was selected by the MS state key. Publication does not verify source currency, positional accuracy, authorization for reuse or geographic coverage.

A test overlay limited network reads to 32 KiB/s with an initial budget of approximately 4 MiB per process. Each process used one Go scheduler thread and a 30% CPU quota. The database had a separate 30% quota and 256 MiB memory limit. Each provider request had one attempt. No production registry was changed.

## Services

For each service the source count comes from an independent ArcGIS count query. The worker first ran the original field lists with only FID 1. Several MARIS services rejected offset pagination. The Atlas adapter requests an ID list and retrieves features in batches by ID. The ledger reports final statewide trials. Source rows for wells refer to the mapped subset.

The [MEMA railroad bridge](import.md) run repeated the original unrestricted query with a pilot ceiling of 2,185 features, 100 features per page and 512 KiB per page. Atlas reconciled the count with distinct IDs and published all 2,185 records across 22 batches. This exercises retrieval beyond the service’s 2,000-record response limit.

The unrestricted historical gas pipeline and substation queries published 727 and 1,064 rows respectively. The first township acquisition stopped near the test budget. The retry enabled HTTP compression and allowed 4 MiB per decoded page in the test overlay. It published all 1,552 townships from a 5,444,739-byte artifact. No runtime limits or transport defaults changed.

### Large service checks

The unfiltered first division, second division and well services returned 49,865, 198,701 and 181,279 distinct IDs respectively. Each list was contiguous from zero and matched the provider count. With HTTP compression enabled in the harness, the first, middle and last 100 IDs published for both division layers. The middle batches began at 24,900 and 99,300. The subsequent statewide runs used 1,000 IDs per request, HTTP compression and an 8 MiB decoded page limit. Each process had a 64 MiB transfer ceiling, 160 MiB artifact ceiling and 768 MiB transform output allowance. These settings reduce request volume during testing. The standard worker uses 100 IDs per request by default and disables compression. Timing and transfer totals will differ.

### First-division geometry

The normal run staged 49,865 records and failed publication with `invalid_geometry`. The original artifact matched SHA-256 `6e4fdd80d195d77c73b27f0f4d2834000b2e54c9eb0f35d14a25ecbedbfe340d`. A replay substituted this artifact only for acquisition and explicitly enabled [the first-division repair policy](../../../docs/reference-load-behavior.md#mississippi-source-corrections). All 49,865 polygons passed the normal validation gate. Comparing the two GDAL transformations in source order showed two changed geometries and identical output attributes across all records. GDAL warned about DateTime conversion for SOURCEDATE in both runs. Check dates against the original before relying on them. The comparison verifies consistency between transforms only.

Review both geometry changes against BLM records before use. The 198,701 second divisions passed without repair. These layers are planning indexes. Credit BLM via MARIS, disclose modifications and avoid title or survey conclusions.

### Water well correction

The November 2024 [MARIS well service](https://gis.mississippi.edu/server/rest/services/Hydrology/MS_WaterWells_Nov2024/MapServer/0) returned `NaN` geometry for FIDs 62, 63 and 181263. Staging rejected the entire 300-record sample with `missing_geometry`. A non-null attribute test still counted all 181,279 records, and the service rejected null tests on Shape.

Every one of the 344 records satisfying `Latitude = 0 OR Longitude = 0` returned a NaN X coordinate. None intersected the global WGS84 envelope. The [corrected count](https://gis.mississippi.edu/server/rest/services/Hydrology/MS_WaterWells_Nov2024/MapServer/0/query?where=Latitude+%3C%3E+0+AND+Longitude+%3C%3E+0&returnCountOnly=true&f=json) was 180,935 both with and without that envelope, matching the entire mapped set. The disabled proposal now uses `Latitude <> 0 AND Longitude <> 0` for this release only. The corrected statewide query published all 180,935 mapped wells. The same FID ranges (0–99, 90600–90699 and 181179–181278) published all 297 mapped records. The projection still excludes owner and driller names. No records were deleted, and validation still rejects missing geometry.

Recheck both sets before switching releases. The sentinel values are provider-specific. Keep the 344 unmapped records outside spatial publication and consult the source for nonspatial research. The catalog applies to new imports. Review conflicts with existing definitions before applying any change.

## Archives

All eight archives returned HTTP 200 for HEAD. ZIP directory range reads confirmed matching SHP, SHX, DBF and PRJ members by basename, including the nested dam and road layers. The source row estimate is the number of eight-byte index entries following the 100-byte SHX header, calculated from uncompressed member sizes. Deleted records and filtering can affect comparisons.

For the two buffered datasets, the test database used a simplified [Census TIGERweb state outline](https://tigerweb.geo.census.gov/arcgis/rest/services/TIGERweb/State_County/MapServer/0) selected by STATE 28 in EPSG 4326 with maximum allowable offset 0.001 and five decimal places. PostGIS applied ST_MakeValid before use. The worker retained 3,333 of 3,345 gages and 27 of 97 levee records. Repeat with the published federal boundary before relying on edge features.

### Road archive

The worker downloaded all 39,924,033 bytes at 32 KiB/s. The retained archive matched the acquisition digest `aee130840914bd2489921e7eb9792a60bbf508ea0e917d7df9375d8671e45bd4`. Transformation exceeded the initial 8 MiB output cap. Replaying the same archive with a 768 MiB disk output allowance staged 293,368 records. The disposable database entered recovery during publication. A second replay under the same 256 MiB database memory limit used 16 MiB shared buffers, 2 MiB work memory and 16 MiB maintenance memory, with JIT and parallel query workers disabled. All 293,368 records published with valid geometry. This verifies the full source through acquisition and cached replay in separate jobs.
