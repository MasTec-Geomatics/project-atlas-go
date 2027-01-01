# Federal loader checks

**28 December 2026.** All 24 federal seed destinations have a positive pilot result, including one FEMA replay from cached provider data. Sixteen used inherited routes, seven used alternative routes and FEMA required a field projection and geometry repair. The [DC replay](#dc-publication-replay) documents the original failure and verification of the opt-in worker correction. No registry changes or scheduled runs are authorized by this evidence.

## Initial replacement checks

Checks on 18 December 2026 used the Atlas development image on its default Docker network. The four inherited NASA endpoints share a hostname. A service outage or a missing IPv6 route can therefore affect all four layers together. The following independent sources responded without credentials. These are historical reference products. Do not use them to infer current facility status, locate underground assets, determine legal service boundaries or rule out hazards.

## Direct archives

- **30 · Quaternary faults.** The [USGS Earthquake Hazards Program](https://www.usgs.gov/programs/earthquake-hazards/earthquake-geology) links its [GIS archive](https://earthquake.usgs.gov/static/lfs/nshm/qfaults/Qfaults_GIS.zip). A bounded HTTP 206 response reported 32,371,696 bytes and Last-Modified 23 February 2026. Use the basename `Qfaults_US_Database.shp` to select `SHP/Qfaults_US_Database.shp` for national fault traces. Other members include fault areas, California offshore features and a 2020-named geodatabase. The server timestamp does not establish a new survey vintage. [USGS licensing](https://www.usgs.gov/data-management/data-licensing) distinguishes federal public-domain work from contributed material. Credit USGS and retain contributor conditions.
- **41 · Power plants.** The [EIA ZIP](https://www.eia.gov/maps/map_data/PowerPlants_US_EIA.zip) returned HTTP 206 with 1,539,615 bytes and Last-Modified 31 January 2022. Select `PowerPlants_US_202108.shp` and label it as an August 2021 snapshot. [EIA reuse terms](https://www.eia.gov/about/copyrights_reuse.php) allow use and distribution of federal content. Credit EIA and preserve any third-party restrictions. The [Esri alternative](https://www.arcgis.com/home/item.html?id=b063316fac7345dba4bae96eaa813b2f) returned 13,446 points on a count request, but carries separate Esri license terms.

## ArcGIS distribution copies

Both hosted copies advertise public use with a metadata review notice. Neither promises capacity for unattended bulk requests. Both returned a count and a separate single-feature geometry sample through form-encoded POST requests to layer zero's `query` endpoint. Both report Web Mercator (3857) and 2,000 records per response. Check the layer's actual object ID field and reconcile IDs before publication. Keep attribution and update dates with derived products.

- **36 · Electric power transmission.** [U.S. 2018 item](https://www.arcgis.com/home/item.html?id=8f4b292f634b4ca496e29d2ff75bebe3), [feature service](https://services3.arcgis.com/0OPQIK59PJJqLK0A/arcgis/rest/services/electranslines_us_2018/FeatureServer/0). Distributor mapgeohub credits ORNL, LANL, INL and NGA HSIP. Count 74,553 polylines. Page by FID even though OBJECTID also exists. Underground coverage depends on available sources. The distributor advises checking completeness and currency with the originator.
- **42 · Retail electricity territories.** [NBAM distribution](https://www.arcgis.com/home/item.html?id=597555ce8e4a4892a030784a7c657fdd), [feature service](https://services3.arcgis.com/OYP7N6mAJJCyH6hd/arcgis/rest/services/Electric_Retail_Service_Territories_HIFLD/FeatureServer/0). The distributor credits ORNL and DOE CESER and says this HIFLD copy was downloaded 21 August 2025 and will not be updated. Count 2,931 polygons. Page by OBJECTID. Suppress unnecessary contact fields.

## Live publication results

An isolated Atlas worker in the development image used live HTTPS responses, the registry, River, GDAL and disposable PostgreSQL 18 with PostGIS 3.6. Each published row count matched the count of valid, nonempty SRID 4326 geometries in the target state. The pilot used [Census TIGERweb outlines](https://tigerweb.geo.census.gov/arcgis/rest/services/TIGERweb/State_County/MapServer/0) generalized at 0.0005 degrees, except for the small soil test. These counts are reproducibility checks for those masks and source editions. They do not certify completeness across all states.

| Layer | Pilot | Rows | Verification |
|---|---|---:|---|
| soils.quaternary_faults | NV | 18,147 | ZIP selection, transform and clip. The initial 32 MiB test transform cap failed. A 512 MiB test cap succeeded, below the default worker limit. |
| energy.power_plants | RI | 75 | Direct archive, August 2021 snapshot |
| energy.transmission_lines_hifld | RI | 153 | Historical lines across multiple feature batches |
| energy.retail_service_territories | RI | 13 | Explicit fields excluding telephone and street address |
| energy.wind_turbines | AK | 144 | [USGS](https://energy.usgs.gov/arcgis/rest/services/Hosted/uswtdbDyn/FeatureServer/0) state predicate and spatial envelope |
| energy.wind_turbines | AL | 0 | Zero count plus empty ID array. Confirmed successful no-op in execution history. |
| transportation.special_use_airspace | AL | 40 | [FAA service](https://services6.arcgis.com/ssFJjBXIUyZDrSYZ/arcgis/rest/services/Special_Use_Airspace/FeatureServer/0) envelope prefilter and exact clip. National count was 1,545. Provider throttling remains possible. |
| soils.map_units | AL sample | 2 | [USDA WFS](https://sdmdataaccess.sc.egov.usda.gov/Spatial/SDMWGS84Geographic.wfs) extent -86.64,32.5,-86.639,32.501. GML3 returned two hits and two features. |

USDA's default hits format omitted the count. The shorthand provider profile requests GML3 and honors latitude-first EPSG:4326 coordinates. Planning excludes boundary-only cells and allows up to 2,048 half-degree cells. Alaska exceeded the old 1,000-cell bound on a generalized outline. Full-state soil downloads and nationwide throughput were not tested.

## Applying the corrections

The [federal package](../research/exports/atlas-sources/federal.json) contains four disabled replacements and the existing disabled Census school district proposal. The original NASA hostname returned an IPv6 address only. A development container without IPv6 reported network unreachable. A separate IPv6 test connected but yielded no response within 18 seconds. These checks do not establish the production network configuration.

1. Confirm the editions and rights are suitable. Register each exact HTTPS hostname under a single approved provider. The school district proposal requires `www2.census.gov`. The replacements use `earthquake.usgs.gov`, `www.eia.gov` and `services3.arcgis.com`. Verify provider pacing, automation permissions, attribution and downstream rights independently.
2. Preview the package on Sources. Import adds definitions. It does not disable the four legacy NASA routes. Before enabling a replacement, disable the corresponding legacy route and verify the active revision, output columns and schema compatibility. Keep the old revision for rollback. Do not run both together.
3. Retain the existing wind, FAA and soil URLs. Confirm the soil provider has `wfs_shorthand_bbox` enabled. Load the state boundary first. Recheck the result in a pilot state before scheduling. A zero-record no-op leaves any earlier data in place.
4. On rollback disable the replacement. Restore an earlier source only after verifying it is accessible and suitable. This PR changes no deployed registry.

## Federal provider follow-up on 28 December 2026

The [seed mapping](../research/exports/atlas-sources.csv) contains 24 federal definitions. The seven worker pilots above and the following 17 provider checks account for all of them. The additional school district proposal is outside the seed set. These host-side checks used public data and did not exercise Atlas publication, verify refresh behavior or authorize scheduling.

### Files and selection

Use RI and FIPS 44 in the mapped URLs. GDAL read the complete archives for IDs 1–4. SQLite dialect counts of distinct GEOID and valid geometry matched the selected row count for each Census file.

| ID | Selection | Result |
| --- | --- | --- |
| 1 | TIGER 2026 states, STATEFP 44 | One valid state, GEOID 44. STUSPS RI selected the same state. |
| 2 | TIGER 2026 counties, STATEFP 44 | Five valid counties, GEOIDs 44001 through 44009 |
| 3 | TIGER 2026 Rhode Island places | 36 valid places with STATEFP 44 |
| 4 | RI_Wetlands in RI_geopackage_wetlands.gpkg | All 55,229 polygons passed ST_IsValid. The configured selection retains 34,820 across estuarine and marine wetland (2,767), freshwater emergent (4,473) and freshwater forested/shrub (27,580). |
| 5, 6 | FY26 CONUS 3DHP ZIP, first 2 MiB | The first member is 3dhp_all_CONUS_20260112_GPKG.gpkg. Its inflated prefix has a SQLite signature and contains both hydro_3dhp_all_flowline and hydro_3dhp_all_waterbody strings. |

The 3DHP ZIP64 local header reports 60,256,366,592 bytes expanded for that member alone. String matches cannot establish readable tables or coverage. Keep both loads blocked under the [large-load limits](large-loads.md) pending capacity and a complete archive rehearsal.

### ArcGIS checks

Form-encoded POST used the configured predicates with RI substituted. For clipped layers the query also intersected the EPSG:4326 envelope from (-71.91, 41.14) to (-71.12, 42.02). Each row below had the same provider count, distinct object ID count, returned feature count and number of populated geometry objects when requesting all IDs with all fields and outSR 4326. This compares totals only. Exact returned ID membership, geometry validity and state clipping still need worker verification.

| ID | Layer | Query scope | Features |
| --- | --- | --- | ---: |
| 22 | Dams | Envelope | 357 |
| 33 | Superfund | STATE_CODE | 13 |
| 34 | Risk index tracts | STATEABBRV | 247 |
| 71 | Railroads | STATEAB | 454 |
| 73 | Military training routes | Envelope | 3 |
| 74 | Class airspace | Envelope | 29 |
| 75 | Airports | Envelope | 33 |

**31 and 32, critical habitat.** Service metadata identifies final features at layer 0 and proposed features at layer 2. Both returned zero count and zero IDs for the envelope. Layer 2 first returned ArcGIS 429 for the large geometry quota. Space requests and repeat with positive coverage before accepting either layer.

**44, solar.** The dynamic service returned ArcGIS 503 twice. The [USGS download page](https://energy.usgs.gov/uspvdb/data/) links a [Shapefile archive](https://energy.usgs.gov/uspvdb/assets/data/uspvdbSHP.zip). GDAL read 6,611 polygons from uspvdb_v4_0_20260414.shp. All 71 selected by p_state = 'RI' passed ST_IsValid. Archive SHA-256 was `050412fbd7d31d3bebc5f2250a3dbdda451ddbe0bfda7d8173a903fd56d788fa`. Compare field names, types, edition, attribution and state selection before proposing a replacement. The download URL can change editions.

**7, FEMA flood hazards.** With DFIRM_ID LIKE '44%', GET returned 8,347 records by count and 8,347 distinct IDs. Both statewide POST attempts reset during ID enumeration. Prefix 44001 returned 195 distinct IDs and 195 populated geometries by POST. Four other county probes reset at count (44005, 44009) or IDs (44003, 44007). Smaller requests alone did not resolve the problem. Reproduce with the [worker POST path](../api/internal/acquisition/arcgis.go) and reconcile all IDs before treating the route as reliable.

## Worker results recovered from 28 December 2026

At revision `f8b4e52`, 16 additional federal layers had positive publication results. Together with the seven earlier pilots this covers 23 of 24 seed destinations. Seven of the 23 used alternative routes (5, 6, 30, 36, 41, 42, 44). These are pilot results only. No deployed configuration changed.

The host-side Go test overlay imported legacy definitions into disposable PostGIS 18-3.6 databases, submitted one dataset at a time per worker through River, and queried the target state after execution succeeded. Each count below matched the count of valid, nonempty SRID 4326 geometries. The Rhode Island and DC suites were interrupted during FEMA work. Only completed per-layer checks are counted. Each state used the actual TIGER state file.

| ID | Destination | State | Published rows |
| --- | --- | --- | ---: |
| 1 | boundaries.states | RI | 1 |
| 2 | boundaries.counties | RI | 5 |
| 3 | boundaries.places | RI | 36 |
| 4 | hydro.wetlands | RI | 20,220 |
| 5 | hydro.flowlines | RI | 10,816 |
| 6 | hydro.waterbodies | RI | 4,578 |
| 22 | hydro.dams | RI | 233 |
| 31 | environment.critical_habitat | OH | 6 |
| 32 | environment.critical_habitat_proposed | NC | 2 |
| 33 | environment.superfund_sites | RI | 13 |
| 34 | environment.risk_index_tracts | RI | 247 |
| 44 | energy.solar_plants | RI | 71 |
| 71 | transportation.railroads | RI | 454 |
| 73 | transportation.military_training_routes | RI | 3 |
| 74 | transportation.class_airspace | RI | 23 |
| 75 | transportation.airports | RI | 22 |

The [federal clipping rule](../api/internal/registry/config.go) overrides the legacy clip flag for every layer except states. [Publication](../api/internal/spatial/publication.go) intersects features with the state, preserves their dimension and removes empty results. Wetlands staged 34,820 rows before clipping. Published counts alone cannot establish complete source coverage.

### Alternatives and remaining failures

- **5 and 6.** The [USGS 3DHP service](https://3dhp.nationalmap.gov/arcgis/rest/services/usgs_3dhp_all/FeatureServer) layers 50 and 60 used ArcGIS queries with all fields, a state envelope and 1,000 IDs per page in the pilot. The worker default is 100. The [quarterly service and annual archive](https://www.usgs.gov/3d-hydrography-program/access-3dhp-data-products) have different release schedules. The annual archive remains unverified.
- **44.** The USGS Shapefile above used a p_state keep filter with the state abbreviation. This result applies only to that alternative.
- **31.** Ohio succeeded. North Carolina exceeded the 64 MiB ArcGIS page limit with both 100 and five IDs per request. The logs do not establish which feature caused the overflow.
- **7.** Rhode Island recorded a retryable connection reset. DC acquired 11,863,239 bytes and transformed the artifact. [Staging](../api/internal/spatial/stage.go) rejected the fields before inserting any rows. A retry reused the artifact and failed again. The log does not identify the offending key. Inspect transformed property names for case-insensitive duplicates, invalid column identifiers and collisions after reserved-name rewriting. Preserve the conflict check. Test any explicit field mapping or projection against a small fixture before another live run. The digest `a5122ed35f982246dad3b5afa91e0571d7d589767868870b0de09990e688d6fe` identifies the DC artifact. The temporary copy was removed.

### FEMA field conflict replay

The [layer 28 metadata](https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/28?f=json) retrieved on 28 December lists 25 attributes and one geometry field. Two computed doubles, `SHAPE.STArea()` and `SHAPE.STLength()`, survive an ESRIJSON to GeoJSONSeq conversion with punctuation intact. Both violate the [staging identifier rule](../api/internal/spatial/stage.go). [Registry validation](../api/internal/registry/config.go) also rejects those names as field mapping inputs. This reproduces a sufficient cause of the DC error with synthetic values. The deleted response cannot confirm the exact key encountered first.

Run the [offline replay](../research/tests/check-fema.py) from the repository root with GDAL installed.

```sh
PROJ_NETWORK=OFF GDAL_NUM_THREADS=1 python3 research/tests/check-fema.py
```

The replay checks the wildcard failure against the staging name pattern, checks that all 23 remaining attributes survive without collisions, and prints a candidate URL with explicit outFields. The [ArcGIS adapter](../api/internal/acquisition/arcgis.go) requests geometry separately. The candidate retains OBJECTID, GlobalID, DFIRM_ID, flood zone and subtype, SFHA flag, base flood elevation, datum and units. It omits the provider's computed area and length. Review that omission before adoption. No seed or registry was changed.

The offline field check alone does not establish provider or publication compatibility. The following pilot exercises the projection with live data.

## DC publication replay

On 28 December 2026 the worker at `f8b4e52` used the URL emitted by the offline check with FIPS 11, 100 IDs per page and a [Census TIGERweb state outline](https://tigerweb.geo.census.gov/arcgis/rest/services/TIGERweb/State_County/MapServer/0) generalized with maxAllowableOffset 0.0005 in EPSG:4326. A temporary test overlay throttled socket reads. After one connection reset, the worker acquired the projected layer and staged 652 features. Publication rejected invalid geometry, including on cached retries.

GDAL found ring self-intersections on OBJECTIDs 17580045 and 17580119. An isolated test overlay replayed the same ESRIJSON artifact instead of contacting the provider again. It ran GDAL 3.13.3 with `-makevalid` added to the normal transform arguments. The worker staged all 652 features. Standard PostGIS validation and clipping published **650** valid, nonempty SRID 4326 geometries. All 650 had distinct OBJECTIDs and non-null FLD_ZONE values. Both repaired IDs survived. A separate GDAL intersection check identified 17579661 and 17580074 as disjoint from the generalized mask.

| Evidence | SHA-256 |
| --- | --- |
| 11,810,386-byte projected ESRIJSON | `acfca6f7a5a99a1a31cff6245fe12060c355b06addd9ec60b15871d11304ce33` |
| 1,337-byte generalized DC outline | `1e3136a30693216ffeb76b48aa194bdd305d5bdc94488b81ca23441357655a01` |

The overlay and provider data are temporary research inputs. The default policy still rejects these geometries. A repair can change polygon topology. Review the two repaired features against the effective source before adopting a source-specific correction. Do not apply automatic repair across datasets. Rhode Island transport reliability and completeness against effective flood maps remain unverified.

## Integrated worker verification

The [additional correction package](../research/federal/corrections.json) contains five disabled Heavy definitions. It is separate from the generated research catalog so the original observations and previous import proposals remain reproducible. Use the [operator instructions](reference-load-behavior.md#federal-source-corrections) before activation.

The integrated worker replay used the cached DC response above and the same generalized boundary. The test supplied the cached bytes at the acquisition step and configured the provider policy in disposable PostGIS. It used the ordinary ogr2ogr binary without the experimental wrapper. The recorded transform output included `make_valid: true`. All 652 features staged and 650 distinct OBJECTIDs published with valid nonempty SRID 4326 geometry, including both self-intersecting inputs. All published rows had a flood zone. No fresh statewide download or production run was performed during integration.

## All states verification

In Reference Administration, choose **All states (Federal only)** and select all layers to request federal coverage for the 50 states and DC. The selection uses enabled registry revisions. Importing disabled proposals alone leaves the old routes in use.

For a rehearsal without changing the server, use [check-federal.sh](../research/tests/check-federal.sh) from the repository root with cached Go dependencies, Docker and the PostGIS test image.

- `research/tests/check-federal.sh --all-states` imports the 24 destinations into disposable PostGIS, validates 1,224 requests through the batch planner, queues them in one transaction and resolves the pinned configurations. No worker runs.
- `research/tests/check-federal.sh --live --all-states` also requires GDAL and public provider access. It starts one worker, checks execution history and compares publication counts with valid, nonempty SRID 4326 geometries per state. Confirmed empty results are reported separately and leave any previous slice untouched. Failures make the check fail. This is a full download with no aggregate bandwidth or storage cap. Use a suitably provisioned test host. Allow for the cache, working data and all published tables.

The disposable registry substitutes proposals for IDs 5, 6, 7, 30, 36, 41, 42, 44 and 74 and enables FEMA NFHL, FAA Class Airspace and USPVDB geometry repair. The USDA provider needs shorthand WFS bounding boxes. The additional school district proposal is outside the 24 destinations. Review licenses, source editions, provider terms and active revisions before rollout. Neither check changes a deployed registry.

ArcGIS feature pages that exceed the byte limit are retried with fewer IDs. A single oversized feature still fails. Compressed responses must fit both encoded and decoded limits. When a provider returns HTTP 429 or ArcGIS error 429 without a Retry-After header, the worker shares a one-minute cooldown across the provider. An explicit Retry-After takes precedence.

### Verification checkpoint on 1 January 2027

The [state-by-layer matrix](../research/reports/federal-publications-2026-12-31.csv) records the latest completed worker result for each selection. **945 publications** contained 8,955,386 valid rows. **76 confirmed empty selections** made no replacement. **203 selections remain unverified**. A `failed:` prefix names an unresolved failure. A numeric cell gives the published row count. An `empty` cell records a confirmed no-op and `untested` means there is no completed result. These totals do not establish rollout readiness.

The batch planner accepted all 1,224 selections together. Initial live checks used disposable databases, TIGER 2026 outlines, one worker, smaller limits and a throttled HTTP transport. Remaining checks ran on a dedicated research host with PostGIS 3.6 and a single worker, using freshly published TIGER 2026 outlines. The [provider settings](../research/federal/verification-policies.json) apply only to research. Successful reruns replace earlier errors in the matrix. Texas dams and Missouri places succeeded on retry without a demonstrated cause for their initial errors. Class airspace results span the initial configuration, two geometry repair reruns and 39 selections with 20-feature pages. Solar results include four reruns with the repair setting. This is cumulative evidence across revisions. A complete run on the final configuration remains outstanding.

The [county reconciliation](../research/reports/federal-counties-2026-12-31.csv) uses the DBF and index in `tl_2026_us_county.zip` (artifact digest `b527c9ba7aeb8f17ef118f026eae5e5a938aa1d00b873bc32342d0dce59321c0`). The file has 3,235 distinct GEOIDs, including 3,144 for the 51 jurisdictions. All 51 publication counts matched. The first 18 accounted for 1,115 rows and the 33 remote loads accounted for 2,029.

The [isolated host execution ledger](../research/reports/federal-executions-2027-01-01.csv) records 506 completed attempts through 1 January. Its columns are execution ID, legacy source ID, jurisdiction, outcome and published count or failure category. This includes superseded failures and cancellations. The cumulative matrix retains its original filename and also includes earlier runs on disposable databases. The six unresolved results are West Virginia railroads, Connecticut and Delaware flood zones, Massachusetts soils, New Jersey waterbodies and Indiana flowlines. Minnesota wetlands was interrupted by the disk guard before publication. See [research recovery](research-recovery.md) for continuing after a workstation change.
