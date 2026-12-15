# Wetlands failure replay

Issue #17 concerns two failed stages in later-canceled development runs. The replay used private scratch copies of the public USFWS state GeoPackage archives, verified against the recorded artifact digests. No database publication or live provider request was needed for the file comparison. The logs retained stage categories only, so this reproduces failures with the pinned inputs rather than recovering the original exception text.

Use the NWI state layer (`AR_Wetlands` or `AL_Wetlands`) and the catalog's `WETLAND_TYPE` selection of Freshwater Emergent Wetland, Freshwater Forested/Shrub Wetland and Estuarine and Marine Wetland. The replay used GDAL 3.13.3, GeoJSONSeq and EPSG:4326.

## Arkansas staging

The 817,947,199-byte archive produced 490,516 features before selection. At historical precision only OBJECTID 12320 exceeded the 16 MiB per-feature budget. Its Riverine feature occupied 23,927,994 bytes including the newline, increasing to 39,377,597 at fifteen decimals. The Go scanner rejected it before evaluating the keep filter. Python at `f9ecbeff` stages via the PostgreSQL driver and applies filters in the database, without this intermediate line limit.

For a single eligible text filter on a named GeoPackage layer, the worker now checks field metadata and restricts conversion to candidate rows. It passes ambiguous values to staging and retains the Go filter, size limits and validation gates. Other filters still run in staging. The fifteen-decimal replay of the three labels matched the source count of 147,199. The largest selected line was 5,427,558 bytes excluding its newline.

`TestOGRWetlandsExcludesOversizedRiverBeforeConversion` uses a reduced output budget. A selected over-limit feature still fails. `TestOGRKeepEmbeddedNULForStaging` covers ambiguous text. Investigate `feature_limit` separately from the whole-file `transform_limit` before changing configuration.

## Alabama publication

The 758,545,760-byte archive yielded 221,311 matching features, equal to the recorded stage count. The historical seven-decimal conversion collapsed OBJECTID 93894 to two distinct points. Other polygons developed ring intersections. The first twelve invalid features in the replay were valid in the original GeoPackage and at the current fifteen-decimal precision. The comparison was capped at twelve failures. It does not certify the validity of every remaining feature.

Python's PostgreSQL staging path avoids that seven-decimal serialization. Go already uses fifteen decimals and XY. `TestOGRWetlandsRetainsNarrowPolygon` checks preservation of narrow polygons. The PostGIS test `TestPublicationKeepsExistingSlicesAndRejectsInvalidGeometry` rejects the collapsed Alabama feature with `invalid_geometry` and checks the existing slice after both validation and staging failures. Do not repair or discard invalid selected features automatically.

Before cutover, rerun both complete state loads on an isolated restore with approved boundaries and target grants. Verify clipping, coverage, state views and provenance. Compare new provider releases separately.
