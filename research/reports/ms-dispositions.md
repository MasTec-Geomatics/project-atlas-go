# Mississippi qualification · 17 December 2026

**15 of 197 records qualify for disabled import.** The [decision ledger](../exports/dispositions.csv) gives each dataset exactly one primary disposition, a selected method, a reason, evidence and any substitute. Join the method to [verification history](../exports/verification-history.csv) and [rights](../exports/rights.csv) for underlying observations. The [inventory](../exports/mississippi.csv) has 211 methods because 14 additional delivery routes now share existing dataset identities.

The first pass verified two MEMA endpoints but stopped at many service directories. It also counted 70 county parcel services individually, plus statewide releases, historical cuts and viewers. Separating alternate routes from dataset identities and checking publisher terms, ZIP member names and individual REST layers initially added 15 proposals. Two withdrawals bring the total to 15. MEMA disclaims ownership of evacuation routes, and the publicly downloadable cemetery archive lacks a verified public-only subset. No provider registration was used as an exclusion. Approval here means a disabled definition can be created. It never authorizes unattended requests or field reliance.

| Ledger code | Records | Controlling decision |
| --- | ---: | --- |
| ready | 15 | Eight Direct HTTP archives and seven ArcGIS REST queries including the MEMA bridge route. |
| federal | 16 | Reuse the shared national method for overlapping scope. Its own validation gaps remain. |
| alternative | 89 | 70 Forestry Commission parcel layers and 19 other parallel or older distributions. Retain for comparison or fallback. |
| registration | 0 | Provider prerequisites are independent of eligibility. |
| technical | 13 | Resolve release, layer, field, archive or vintage evidence. |
| licensing | 26 | Obtain an affirmative release or resolve conflicting conditions. |
| unsupported | 4 | Atomic parcel assembly or external raster delivery remains open. |
| manual | 9 | Document selection, orders, individual instruments or station sessions require an operator. |
| display | 24 | A viewer, report or index is the only established route. |
| unsuitable | 1 | Exclude sensitive archaeology. Seek authorized public summaries. |

## Texas comparison

The [seed mapping](../exports/atlas-sources.csv) groups the 88 Texas definitions by destination schema. Mississippi counts below use the 14 research topics, which separate flood from hydrography and group soils with geology. [All 88 individual decisions](../exports/tx-ms.csv) identify the closest available context and remaining limitations. A substitute need not reproduce Texas legal concepts.

| Texas schema and seed count | Mississippi records / ready | Decision |
| --- | ---: | --- |
| land · 41 | 93 / 3 | [BLM first and second divisions and townships](../states/ms/land.md) support planning. County parcel ZIPs cannot be published one at a time as a complete state. Confirm ROW, reservations and recorded rights separately. |
| energy · 11 | 8 / 2 | [Substations and gas pipelines](../states/ms/infra.md) are historical. Retain transmission and generation cuts as alternatives to federal 36 and 41. Mirror health remains uncertain. July 2025 oil well terms and directional coverage remain open. No CREZ assumption. |
| utilities · 3 | 10 / 1 | [Water wells](../states/ms/infra.md) exclude owner and driller names. Construction and plugging logs remain separate. PSC terms are pending for five service territories. |
| transportation · 2 | 14 / 2 | [Statewide MDOT roads](https://maris.mississippi.edu/METAdata/METAdata_Transportation/MS_MDOTLRM_Nov25_meta.pdf) plus [railroad bridges, with evacuation routes held for licensing](../states/ms/import.md). Verify classification and linear measures separately. |
| hydro · 14 | 7 / 3 plus flood 4 / 0 | [Gages, dam safety sites and levee areas](../states/ms/env.md). Use federal 3DHP, WBD and NFHL. Confirm BLE, local drainage and flood studies by basin. |
| environment · 1 | 6 / 2 | [Brownfields](https://maris.mississippi.edu/METAdata/METAdata_Environmental/MS_Brownfields_2022_meta.pdf) and [NPDES](https://maris.mississippi.edu/METAdata/METAdata_Environmental/MS_NPDES_2022_meta.pdf) are historical releases. Neither substitutes for the Texas-filtered EPA ecoregions seed. Verify permit status and the correct RCRA archive link. |
| soils · 3 | 5 / 1 | [1969 geology](https://maris.mississippi.edu/METAdata/METAdata_Geoscience/MS_SurfaceGeology_1969_meta.pdf) supports context. The [USDA WFS check](../states/ms/control.md) lacked the count needed by Atlas. Fault and site-specific evidence remain open. |
| cultural · 13 | 7 / 0 | Hold [cemetery points](../states/ms/env.md) until the releasable subset and fields are verified. Reuse public NPS data and request current district and marker coverage from MDAH. |
| no TX control schema | 5 / 1 | Historical HARN site index. Confirm current mark recovery through NGS. |

The eight TX schema rows account for 14 proposals and control contributes the fifteenth. Other topics have no dedicated TX state seed group. Boundary records number 27, elevation nine, imagery one and UAV one with no additional imports. The five control records include one [historical HARN index](https://maris.mississippi.edu/METAdata/METAdata_CadastralPLSS/MS_HARNSites_1993_meta.pdf). Check current NGS datasheets and USM reference sessions independently.

## What was verified

* The [road directory](https://maris.mississippi.edu/HTML/DATA/data_Transportation/MDOTRoadCenterlines.html) lists an annually refreshed, county-referenced statewide product. The 39,924,033-byte November 2025 ZIP has one nested shapefile named MS_MDOTLRM_Nov25. [Atlas selection](../../api/internal/spatial/archive.go) matches unique shapefiles within directories. Validate the projection and mileage against a permitted pilot. The local-only REST layer remains a narrower alternative.
* HTTP 206 tails exposed SHP, DBF, SHX and PRJ names on all eight selected archives. Gages and levees include buffers and request state clipping. [Control and cultural checks](../states/ms/control.md) found empty REST roots where ZIPs remained available. Archive headers and tails do not verify contents, CRS or full transfer.
* [Cadastral](../states/ms/land.md) and [utility](../states/ms/infra.md) layers support object-ID investigation even without offset pagination. Counts alone cannot establish Atlas can enumerate all IDs. Verify response budgets, geometry, fields, snapshot stability and rights before enabling. The very large PLSS second division and well ID sets deserve early capacity checks.
* [County parcel terms](https://maris.mississippi.edu/html/DATA/data_Cadastral/DataDisclaimer_2026.pdf) permit informational use for the October 2026 release. Rights for the 2024 archives remain unknown. The two alternate zones have different schemas and count 878,999 west and 1,127,050 east. Check public-field projections, overlap and completeness before designing generic grouped acquisition. [MS811](../states/ms/control.md) describes restricted FTP access and discontinued updates. No supported GoAnywhere distribution was established.
* [County context](../exports/coverage-context.csv) pairs every local status with a broader lead and limitation. The 971 open local reviews do not establish statewide absence. For example, an open county transportation search can still use statewide MDOT roads. A statewide publisher listing does not prove a particular county has usable features.
