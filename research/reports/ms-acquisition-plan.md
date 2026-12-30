# Mississippi acquisition plan

See the [30 December worker pilots](../states/ms/qualification.md) for measured results and remaining checks on all 15 proposals.

**Decision on 17 December 2026** — Fifteen Mississippi definitions are ready for disabled import into a qualified development registry. No dataset is approved for scheduled operation, infrastructure location, title conclusions, flight authorization or client delivery. Work through the following sequence. Keep historical sources and existing loader definitions intact.

## 1. Qualify the new state package

Consult the [197-record disposition report](ms-dispositions.md) and [row-level decisions](../exports/dispositions.csv). Prioritize the eight file and seven REST definitions in this order.

1. Establish federal boundaries and verify the MDOT state and local road archive. Compare the BLM township, first division and second division layers against source plats. Treat the HARN index as a historical search aid.
2. Check gages and dam safety sites, then clip the buffered gage and levee releases. Verify brownfields, NPDES and mapped rock units against current custodian records.
3. Pilot the water well projection and historical substations and gas pipeline records after disclosure checks. Require operator confirmation before corridor decisions.
4. Pilot only the bridge proposal from MEMA. Hold the evacuation route definition pending authoritative MDOT terms.

Hold the [cemetery archive](../states/ms/env.md) until a custodian confirms the public subset and permitted fields. No import proposal is active.

### Original MEMA checks

Use the [Sources page JSON](../exports/atlas-sources/MS.json) after checking provider registrations below. Preview first. Review the exact [sample and rights evidence](../exports/import-candidates.csv). An unchanged result is safe to leave in place. A conflict or invalid result blocks the entire batch. Resolve it with the maintainer and repeat preview. Never toggle existing definitions as part of importing these packages.

| Order | Disabled proposal | Acceptance before acquisition |
| --- | --- | --- |
| Hold | [MDOT hurricane evacuation routes via MEMA](../states/ms/import.md) → `transportation.evacuation_routes` | 1,306 records counted. One attribute row confirmed FID, ROAD_CLASS and ROAD_NAME. MEMA disclaims authoritative ownership. Obtain MDOT reuse terms, vintage and permitted rate. Check polylines and WKID 4326 against current MDOT route geometry. Use for historical corridor context only. |
| 2 | [MEMA railroad bridges](../states/ms/import.md) → `transportation.railroad_bridges` | 2,185 counted against a 2,000 response cap. Require independent count, distinct FIDs and complete batches. Verify point geometry, identifiers, state bounds, provenance and lineage (September 2, 2009 publication, April 2017 MARIS Mississippi clip, May 4, 2018 MEMA service edit). Keep emergency contact fields excluded. No condition or clearance inference. |

The existing [ArcGIS adapter](../../api/internal/acquisition/arcgis.go) checks counts, enumerates IDs, batches object IDs and verifies returned pages. Pagination support by itself does not demonstrate completeness. Confirm provider limits, coordinate transformations, cancellation, stable versions and a bounded pilot before any statewide run. A failed or changing snapshot must leave the prior publication intact.

## 2. Establish the project frame

1. Use federal seeds 1–3 for state, county and place context. Verify all 82 county GEOIDs, geometry, coastal edges and vintage. Compare [MEMA boundary alternatives](../states/ms/import.md) and effective ordinances. Withhold parallel writes to the same boundary slices. The separate [federal proposal](../federal/README.md) adds unified school districts for administrative screening. Apply it once for all states.
2. Confirm site control using current NGS marks and CORS logs, then [USM static sessions](https://www.usm.edu/gulf-coast-geospatial-center/real_time_network.php). Validate recovery, antenna history, units, epoch and vertical reference before using elevation. Obtain permissions for persistent observations.
3. Check [parcel manifests](../states/ms/local.md) with the assessor for the actual corridor. Start with one authorized county and its neighbor. Check parcel ID uniqueness within jurisdiction and vintage, field minimization, CRS, boundary continuity, rights and retention. Compare PLSS and recorded instruments. Request a [Regrid quote](https://landgrid.com/store/us/ms) only if harmonization gaps justify licensing. Do not purchase. Verify per-user, API, derivative and client rights separately.
4. Qualify [MARIS city and PLSS layers](../states/ms/state.md) and MDOT local roads after upstream terms. Confirm returned object ID sets when offset pagination is absent. Seek official ROW and easements from the responsible agency and recorder.

## 3. Screen constraints before design

* Use federal NWI, effective NFHL with floodways and revisions, 3DHP, soils, habitat and PAD-US. Reconcile basin studies, project dates, vertical units and releases. Follow [federal holds](review-federal.md) on national archive capacity, WFS completeness, mirror failures and precision. Check state permits, current contamination records and restricted cultural exclusions separately.
* Start [energy and utility work](../states/ms/energy.md) with PSC certificated areas and MSOGB surface wells. Require release terms, order dates, current API identifiers and validation against custodian records. Treat older line, pipeline, substation and renewable records as screening leads. Prefer operator records for crossings. NPMS public viewing stays outside ingestion. Verify mineral rights, access, work limits and utility records independently.
* Select elevation by project footprint, flight date, quality level and accuracy report. Confirm horizontal and vertical references per tile. Reserve external storage for imagery, LAS/LAZ and DEMs. Verify imagery dates by seamline and resolve the two [manifest anomalies](review-ms.md). Review current FAA information at use time.

## Import contract and exceptions

| Package | Required allowed host | Existing adapter | Other considerations |
| --- | --- | --- | --- |
| [Federal](../exports/atlas-sources/federal.json) | www2.census.gov | Direct HTTP, ESRI Shapefile | State is null. Atlas resolves the FIPS template in both URL and internal layer. MS ZIP directory only sampled. |
| Federal | earthquake.usgs.gov, www.eia.gov | Direct HTTP, ESRI Shapefile | USGS fault traces and historical EIA plants. |
| Federal | services3.arcgis.com | ArcGIS REST, ESRIJSON | Transmission and retail territory snapshots. See [replacement checks](../../docs/federal-loader-checks.md). |
| [TX](../exports/atlas-sources/TX.json) | services.arcgis.com | ArcGIS REST, ESRIJSON | [Texas transit](../states/tx/import.md) adds one licensed state distribution. Retain attribution and modification notices. |
| [MS](../exports/atlas-sources/MS.json) | services1.arcgis.com | ArcGIS REST, ESRIJSON | One MEMA bridge service. No internal file layer applies to REST. |
| MS | gis.mississippi.edu | ArcGIS REST, ESRIJSON | Six MARIS layers. Compare distinct FIDs and counts. |
| MS | maris.mississippi.edu | Direct HTTP, ESRI Shapefile | Eight ZIPs. Verify unique layer names and projections. |

Check [host matching and conflict rules](../../api/internal/registry/import.go). Each hostname must resolve to exactly one provider. Reuse a matching provider when available. Actual environment registrations remain unknown. Shared ArcGIS hosts need coordinated budgets across publishing organizations. Registration, credentials, rates, request budgets, schedule, geographic eligibility, license approval, retention, version policy, field renaming and transformation grids are outside the [page definition](../../web/src/pages/admin/SourceTransfer.tsx). Honor them separately. Keep a source disabled when a required constraint cannot be enforced.

The [112-row mapping](../exports/atlas-sources.csv) is historical evidence. Reimporting existing enabled definitions with different settings could conflict. The three JSON arrays therefore contain new proposals only. [Technical checks](../exports/technical-checks.csv) and [usage decisions](../exports/rights.csv) cover the larger inventory. Configuration fit does not confer retrieval rights. Sample indicates a scoped response and may be count-only. No unattended acquisition approval follows.

| Generic gap | Preferred route and fallback |
| --- | --- |
| Per-county file lists, irregular filenames and differing schemas | Verify a single stable direct archive first. For many files, evaluate a reusable versioned manifest with exact URLs, member expectations, byte checks, jurisdiction keys and atomic completeness. Never extrapolate an undocumented URL template. |
| Raster, point cloud, STAC and OGC discovery | Prefer documented product selection and individually licensed files. Evaluate generic catalog pagination and external-object validation with footprints, checksum and CRS provenance under [ADR 0020](../../docs/adr/0020-geospatial-file-and-object-storage.md). WMS and WMTS remain display paths unless a separate data grant and delivery method exist. |
| Workbook joins and service-specific identifiers | Request a published spatial extract first. Evaluate reusable keyed joins with multiplicity and version checks for EIA and well tables. Avoid flattening multiple completions into one well. |
| Dynamic survey sessions, authenticated portals, missing WFS counts | Keep authorized session downloads manual. Prefer documented static alternatives. Require generic completeness evidence before automated publication. |
| Restricted, unlicensed or stale releases | Request written scope and currency from the custodian. Preserve the gap when evidence is missing. No scraping or downstream sharing by default. |

No new adapter is required by the 21 proposed imports. Any future capability requires separate approval and tests under [ADR 0021](../../docs/adr/0021-configuration-driven-etl-and-provider-adapters.md).
