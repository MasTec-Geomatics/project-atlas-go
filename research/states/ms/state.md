# Mississippi state and regional evidence · 17 December 2026

[MARIS](https://maris.mississippi.edu/HTML/Maps/MARISMapServices.html) distributes a [service directory](https://gis.mississippi.edu/server/rest/services?f=json). For MARIS entries the owner field identifies the service publisher. Verify the underlying custodian and license separately. Directory findings establish advertised service identifiers only. Dates embedded in names may identify snapshots. They do not establish effective dates or refresh schedules.

## First technical checks

| Layer description | Evidence and pilot decision |
| --- | --- |
| [Updated city limits](https://gis.mississippi.edu/server/rest/services/Administrative/MS_UpdatedCityLimits_May2026/MapServer/0?f=json) | Test ID uniqueness across counties and compare ChangeDate against authoritative local annexations. Record credits for court, consultant, Pearl River E-911 and MARIS contributions. |
| [PLSS first division](https://gis.mississippi.edu/server/rest/services/Cadastral/MS_PLSSFirstDivision_2018/MapServer/0?f=json) | Check PLSSID and FRSTDIVID, duplicate and fractional sections against plats before joining the [other cadastral levels](https://gis.mississippi.edu/server/rest/services/Cadastral?f=json). Treat polygons as a search index. |
| [Sixteenth-section lands](https://gis.mississippi.edu/server/rest/services/Cadastral/MS_16thSectLands_2021/MapServer/0?f=json) | Credits reference [PAD-US 2.1](https://doi.org/10.5066/P92QM3NT). Require current school trust records before interpreting ownership. |
| [Local roads](https://gis.mississippi.edu/server/rest/services/Transportation/MS_MDOTLRM_Nov25/MapServer/9?f=json) | Preserve MDOT SRI and milepoint intervals. Reconcile [other classes](https://gis.mississippi.edu/server/rest/services/Transportation/MS_MDOTLRM_Nov25/MapServer) separately. [MDOT AADT](https://mdot.ms.gov/Applications/TrafficCounters/default.aspx) can associate multiple locations with shared traffic counts. Request recorded right-of-way plans independently. |

These four layer descriptions report no pagination. After permission, exercise the Atlas ArcGIS adapter's object ID batches and compare independent counts, missing IDs and geometry on a bounded area. Check the object ID field explicitly. No feature request was tested. Inconclusive layer-zero checks for NPDES, dam safety, landslide regions and cemeteries remain at directory evidence only.

## Coastal and historical checks

Keep county schemas separate for [MDMR coastal parcels](https://gis.dmr.ms.gov/server/rest/services/BaseData/CoastParcels/MapServer). Verify currency with each assessor. Check recorded title and [Secretary of State tidelands mapping](https://www.sos.ms.gov/publiclands/16th/Tidelands/PDF%20AUG%2016%202006%20SCANS%20TOPO%20QUADS/SEC%20STATE%20TIDELANDS%20%2044%20QUAD%20%20OCEAN%20%20SPRINGS%20%20NON%20AERIAL1.pdf) before interpreting shoreline ownership. [MDEQ's mapping inventory](https://www.mdeq.ms.gov/wp-content/uploads/2025/12/MDEQ-AR-2025_Final.pdf#page=49) supports regional geologic screening. Seek project-scale geotechnical evidence separately.

Request public-only historic extracts and redaction guidance from [MDAH](https://da.mdah.ms.gov/series-files/mdah/s1250/pdf/2025.10.17%20Epacket.pdf#page=53). Exclude private archaeology. Historic scans and cemetery leads need field and custodian confirmation.
