# Provider fields and geometry comparison

Issue #18 compares the Python loader at `f9ecbeff` with the Go worker. The comparison used separate disposable PostGIS 18-3.6 databases and GDAL 3.13.3. No live provider, application database or production role was used.

## Reproduction

Use the [seven fixture definitions](../api/internal/spatial/testdata/provider-parity.json). Each has one GeoJSON feature with the listed properties and a point at `[-97,31,12]`. The null case replaces the geometry with JSON null. The empty case has no features. Convert the measured and nonspatial fixtures to GeoPackage with `ogr2ogr -dim XYZM` and `ogr2ogr -nlt NONE`, respectively.

For the Python comparison, use the baseline's `src.reference.load.stage` and `swap` on each file in its own `hydro` layer with state TX, the listed keep filter and clipping disabled. Check the resulting provider columns, geometry and row count. For Go, `just test-integration` runs the `provider comparison` subtest of `TestPublicationKeepsExistingSlicesAndRejectsInvalidGeometry`. It runs the same inputs through GDAL, staging and transactional publication, then rolls back the publication transaction in the isolated fixture.

## Observed behavior

| Input | Python | Go |
| --- | --- | --- |
| Reserved names and decimal | Preserves `ID=7` and `STATE=Texas` as `source_id` and `source_state`. ACRES is 123456789.12345. | Same values. Fresh Go numeric columns use PostgreSQL numeric. Python infers a floating-point type for this decimal. |
| Missing keep field | Rejects with `missing_source_field`. | Rejects with `ErrMissingField`. |
| ID and source_id together | Swap fails when both resolve to the same output name. | Staging rejects the conflict with `ErrFieldConflict`. |
| Name and NAME | GDAL disambiguates to `name=A` and `name2=B`. | Same values through GDAL. Unresolved collisions reaching Go staging directly are rejected. |
| XYZM point | Publishes XY `MULTIPOINT((-97 31))` in EPSG:4326. | Publishes XY `POINT(-97 31)` in EPSG:4326. |
| Empty layer | Swaps in zero rows for this ordinary layer. | Rejects with `ErrEmptyResult`. |
| Nonspatial table and null feature | Each publishes one row with null geometry. | Rejects both with `ErrMissingGeometry`. |

## Accepted behavior and cutover checks

The owner accepted the Go behavior above for this reference loader cycle (#18). Keep the current geometry and numeric types and continue to reject null geometry, nonspatial features and unverified empty replacements.

- Verify the required geometry type for unclipped targets and downstream QGIS projects. Python promotes single geometries to multipart. Go preserves single geometry types on this path. The [database design evidence](reference-db.dbml) includes Point destinations such as `cultural.markers`, so unconditional promotion could break writes. Check numeric column types against inherited tables and downstream readers during restore.
- Confirm whether any relied-upon source needs a nonspatial table, null geometry or legitimate empty replacement. [ADR 0024](adr/0024-dataset-validation-and-schema-management.md) requires validation and evidence before replacing a slice with zero rows. Preserve the previous slice on rejection. Any exception needs an approved dataset-specific contract and tests.
