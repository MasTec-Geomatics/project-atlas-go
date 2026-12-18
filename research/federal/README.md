# Federal evidence

The [federal inventory](../exports/federal.csv) includes 48 SurveyOS US products with 69 methods and 85 inherited observations. Original IDs below 1000 retain their upstream meaning. The [upstream review](https://github.com/TechSolvd/surveyos-reference/blob/3a53458f857ee934c516a137028b092b350f219c/reports/review-federal.md) supplies context. See [Atlas consolidation](../reports/review-federal.md) for the 24 configured extractions. Seed method numbers equal 1000 plus the historical ID. The mapping export is authoritative for joins.

## New boundary proposal

The [2026 Census listing](https://www2.census.gov/geo/tiger/TIGER2026/UNSD/) includes state ZIPs. A bounded final 2,048-byte range of the [Mississippi archive](https://www2.census.gov/geo/tiger/TIGER2026/UNSD/tl_2026_28_unsd.zip) identified the SHP, SHX, DBF and PRJ member stem. Substitute the Atlas state FIPS token in both URL and internal layer. Inspect actual PRJ, GEOID uniqueness, polygon validity, district type and release before use. Unified districts exclude districts organized only by education level. Resolve ZIP existence separately for each state. Keep federal clipping enabled. Preserve the [reproduction notice](https://www2.census.gov/geo/pdfs/maps-data/data/tiger/tgrshp2026/TGRSHP2026_TechDoc.pdf#page=12).

The [TIGERweb fallback](https://tigerweb.geo.census.gov/arcgis/rest/services/TIGERweb/School/MapServer/0?f=json) publishes GEOID, SDUNI, STATE, LOGRADE and HIGRADE. A [count check](https://tigerweb.geo.census.gov/arcgis/rest/services/TIGERweb/School/MapServer/0/query?where=STATE%3D%2728%27&returnCountOnly=true&f=json) returned 137 for MS. Compare release and identifiers before treating this as a control total. No other state was sampled.
