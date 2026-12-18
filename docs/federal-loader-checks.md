# Federal replacement source checks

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
