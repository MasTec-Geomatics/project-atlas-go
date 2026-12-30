# Texas loader qualification · 28 December 2026

[Per-source checks](checks.csv) cover all 88 Texas seeds at `45fc948`. Join by legacy ID to the [original definitions](../../exports/atlas-sources.csv). The [separate transit proposal](import.md) is outside the 88. No active registry, deployment or original mapping changed.

| Publication evidence | Definitions | Result |
| --- | ---: | --- |
| Complete ArcGIS seed query | 8 | 1,317 valid rows |
| One ID through the live worker | 52 | 46 original field selections, three corrected projections and three reduced well projections |
| Cached county members | 21 | 9,428 valid rows across tokens 397, 099 and 103 |
| Cached EPA feature | 1 | Publication succeeded after separate acquisition |
| Cached OSM XML | 1 | 56 power lines from a separate Texas extract |
| Original service timed out | 5 | Each has a separate alternate sample below |

Only the first group exercised the full configured query. These findings do not establish readiness for statewide operation.

## Reading the evidence

- The Go registry validated all definitions together. Each passed inspection configuration, fingerprinting and Texas template resolution. A sample county token tested substitution only.
- For each of 66 ArcGIS services, the checks requested layer metadata and posted the seed predicate with `returnCountOnly=true`. Sixty returned positive counts. For all 26 counts below 2,500 the checks also requested IDs. All 8,407 IDs matched the counts within their respective layers and were unique within each response. No statewide completeness claim follows from matching numbers.
- The four Railroad Commission listings cover 21 definitions. The same file count appears for all definitions using a given share. The final seed is an OSM file.
- Blank cells indicate an unverified or inapplicable check. For ArcGIS the count column refers to the inherited query, even when a pilot used a narrower selection. For a county sample it is the DBF record count. The sample ID is the ArcGIS object ID or share token. A full query means the worker published the same number of rows as the original predicate returned. A sample proves only the selected features. Neither confirms currency, rights or geographic completeness.

## Live publication pilots

The test harness used the Atlas worker, one job at a time, a disposable registry and PostgreSQL 18 with PostGIS 3.6. It checked that each positive job succeeded and all rows for TX had valid, nonempty SRID 4326 geometries. The Go overlay limited network reads to 32 KiB/s with a 4 MiB budget per pilot process, one attempt, 2,000 features and 512 KiB per page. The worker and database each ran with a 30% single-core quota. The ordinary worker allows 1,000,000 features and 64 MiB per page. Pilot limits and sample predicates are never part of the import package.

The eight full-query results were CREZ lines (21), museums (649), courthouses (278), state historic sites (43), coastal zone (1), renewable energy leases (1), groundwater leases (6) and coastal boundary survey (318). Historic trails exceeded the 512 KiB pilot limit with all four lines. Object 3 passed separately.

### Field corrections

Three attributes-only wildcard responses included computed geometry fields whose names fail the [staging identifier rule](../../../api/internal/spatial/stage.go). The [disabled replacement file](corrections.json) selects every other returned attribute, retains the original predicates and requests geometry through the ArcGIS adapter. It omits these provider-computed metrics.

| ID | Source | Columns omitted | Attributes retained | Pilot OBJECTID |
| --- | --- | --- | ---: | ---: |
| 20 | [TWDB major reservoirs](https://gis1.twdb.texas.gov/server/rest/services/WSC-SW-WaterAvailability/TWDB_MajorReservoirs_2026/MapServer/0) | Shape.STArea(), Shape.STLength() | 27 | 1 |
| 27 | [Rock units](https://feature.geographic.texas.gov/arcgis/rest/services/Geologic_Database/GeologicDatabaseofTexas_250k/MapServer/9) | st_area(shape), st_perimeter(shape) | 13 | 2 |
| 28 | [Faults](https://feature.geographic.texas.gov/arcgis/rest/services/Geologic_Database/GeologicDatabaseofTexas_250k/MapServer/3) | st_length(shape) | 3 | 1 |

Each projected pilot published one feature. Rock unit 1 exceeded the pilot page limit. Object 2 passed. Layer 27's metadata exceeded the 128 KiB probe cap, so its field list comes from a single attributes-only query. The replacement retains the original 100-feature page setting. Verify large pages and provider limits before statewide use.

Preview the file on Reference Sources with one approved provider per exact host. The proposals are disabled, marked Heavy and pending rights review. A successful import adds definitions. Inspect each preview and preserve the previous revision for rollback. Before enabling a replacement, confirm downstream field compatibility, review use restrictions and disable the old wildcard route. Never run both routes for the same slice. Rehearse the full source in a qualified environment before scheduling.

## Coverage and availability

- **8, base level engineering.** The [USGS service](https://txgeo.usgs.gov/arcgis/rest/services/FEMA_EBFE/EBFE/MapServer/8) returned 59,385,273 polygons for the unfiltered predicate, above the ordinary worker ceiling. A Texas envelope count timed out. A small Austin envelope identified one polygon for the publication test. A smaller page cannot reduce the index count. Compare [TWDB watershed products](https://www.twdb.texas.gov/flood/science/ble.asp) before defining bounded, nonoverlapping acquisition units. Never substitute an arbitrary row limit.
- **9–13, TCEQ.** Both metadata and count requests timed out on the inherited host. The [TCEQ hydrography page](https://www.tceq.texas.gov/waterquality/tmdl/hydromaps.html) links the official viewer and data portal. The [official viewer](https://tceq.maps.arcgis.com/home/item.html?id=2af56759478d48c69f0ce1457ca0c80e) and [web map](https://www.arcgis.com/home/item.html?id=7e794330ea8c46ea9ca7ed50ee481e4c) reference [SegmentsViewer_PRD](https://gisweb.tceq.texas.gov/arcgis/rest/services/Segments/SegmentsViewer_PRD/MapServer) on the same host. Its layer index also timed out. The viewer labels layers 8 and 7 as stream and reservoir segments, 2 and 3 as reservoir and stream assessment units, and 0 as active stations. These may exclude inactive stations and other area types. Verify custodian, assessment cycle and geometry before adopting another distribution. A timeout does not establish retirement.
- **23–25, TWDB wells.** Counts reached 143,381, 717,455 and 251,949 respectively. The two report projections match the advertised fields. The bounded worker queries request one feature each with only ObjectId and WellType plus geometry. The pilot excludes owner and street fields. Review address and owner information before use.
- **29, rock unit names.** Layer 11 advertises polygon geometry. Both count methods and an extent request timed out. Object 1 exceeded the pilot page limit. Object 2 published as a polygon.
- **35 and 45.** EPA returned 43 IDs for the Texas predicate. The worker failed to acquire features 238 and 339 over the network. A separate form POST returned feature 339, whose cached response published successfully. This does not establish worker connectivity. The reported extent extends beyond Texas and may be service-wide. The GLO interstate query returned 61,257 records and the Texas envelope count was identical. Envelopes do not prove containment. Check exact intersections, border-crossing behavior and the intended coverage before changing clipping. Keep the inherited selection intact.
- **38, OSM.** The original URL redirected twice within the same host. The final dated file returned HTTP 200 with a declared size of 733,062,184 bytes. The local TestOGROSMPowerFields fixture passed. A separate [Overpass](https://overpass-api.de/api/interpreter) query selected ways tagged power=line within (30.20,-97.76,30.25,-97.70) and their nodes. The worker replayed the 59,007-byte XML through the OSM driver and seed filter, publishing all 56 ways. © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright), ODbL. Statewide PBF decoding, minor_line and cable coverage remain unverified. Review attribution and database use before publication.

## Railroad Commission shares

The worker's [GoAnywhere adapter](../../../api/internal/acquisition/share.go) completed a separate session and listing for each share. All four contained exactly the odd three-digit tokens from 001 to 507 plus `FED`. These are provider filenames. Do not infer a county identity or substitute generated county codes for the listing.

| IDs | Pattern | Files |
| --- | --- | ---: |
| 48 | pipeline{county}.zip | 255 |
| 49–51 | well{county}.zip | 255 |
| 52–55 | surv{county}.zip | 255 |
| 56–68 | Basemap{county}.zip | 255 |

The adapter separately downloaded the four archives for token 397. Each matched its recorded SHA-256. A test overlay replaced only the share transfer with the cached archive for each concrete member, leaving extraction, transformation, filtering, staging, validation and publication in place. The basemap exceeded the first 384 KiB test ceiling and fit a 1 MiB retry. All 18 present Shapefile sets had SHP, SHX, DBF and PRJ members with NAD27 declarations. Successful transformation to SRID 4326 does not establish grid availability or survey accuracy. Verify the [RRC source datum](https://www.rrc.texas.gov/about-us/faqs/general-faq/digital-map-information-gis-data/) and transformation against control before spatial use.

| Archive | Bytes | Published members | SHA-256 |
| --- | ---: | ---: | --- |
| pipeline397.zip | 68,527 | 1 | `788027fa4ecef33d498d408816f505a93b87059efb9c1cc6e25976a0db5c9d41` |
| well397.zip | 13,182 | 3 | `d587765ab0f019acc78da62c2f9e9c4c5cf4d95bcc48aa52f5304712f40fd1b3` |
| surv397.zip | 145,813 | 4 | `b6b3107fbc430e07a92472e7682fd83e0fbab4e56eee2bdcb5c0aaf5792651e3` |
| Basemap397.zip | 859,902 | 10 | `fd613751fdf07777bc908b031b7198143081be149c30bc24dc4ce7c1df4963c8` |
| Basemap103.zip | 854,986 | 2 | `6035dab707a1724e96e0cfbec0d35ed426a33dfd29c6b9a850ad418c0c852590` |
| Basemap099.zip | 1,632,876 | 1 | `58d8357b2498b14fee2a5948eaaa2d7806b7ba6005df70911363fb6b6700573f` |

The 099 archive contained 104 entries, exceeding the pilot limit of 100. A replay allowed 104, within the normal worker limit of 10,000. Government land (62) contributed five lines. The 103 archive provided 112 subdivision lines (65) and 39 label points (66). All three additional sets declared NAD27.

IDs 62, 65 and 66 were absent from Basemap397.zip. That does not establish statewide absence. Verify member names, matching SHP, SHX and DBF files, CRS and geometry before relying on any layer. The worker can skip an optional member when another complete shapefile set exists. Reconcile missing members per archive even if the overall job succeeds.

## Separate water layer trials

The [disabled alternatives](alternatives.json) use Houston Advanced Research Center services. Each published one valid feature for OBJECTID 1 through the live worker. The following counts come from separate unfiltered requests. They are excluded from the inherited endpoint results in checks.csv.

| ID | ArcGIS item | Layer | Geometry | Count |
| --- | --- | ---: | --- | ---: |
| 9 | [Segments](https://www.arcgis.com/home/item.html?id=48d5453953114843b2e0ff2a3586f3ef) | 0 | Polyline | 1,244 |
| 10 | Segments | 1 | Polygon | 279 |
| 11 | [Assessment units](https://www.arcgis.com/home/item.html?id=83a4ad6f805e494db25df0f20f81e562) | 1 | Polygon | 650 |
| 12 | Assessment units | 0 | Polyline | 2,063 |
| 13 | [Stations](https://www.arcgis.com/home/item.html?id=2ae487dcc4c54db38387e52ca394d665) | 0 | Point | 10,250 |

The first two items describe circa 2022 data despite “Current” in the service names. Station vintage and inclusion rules remain unverified. Compare identifiers, attributes, spatial coverage, assessment cycle and redistribution terms with TCEQ before adopting any layer. These proposals target the same tables as the inherited sources. Keep them isolated during evaluation.
