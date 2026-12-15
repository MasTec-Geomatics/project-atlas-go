# Python seed source inventory

Captured from a fresh PostGIS database after applying all Alembic migrations at `f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b`. The catalog importer validated and inserted all 112 definitions into isolated Go development PostgreSQL. A second import found 112 existing definitions. This evidence covers seeded configuration. Production additions and provider results require separate verification.

| Legacy source ID | Layer | Coverage | Adapter | Format | Provider verification |
| --- | --- | --- | --- | --- | --- |
| 1 | `boundaries.states` | Federal | Direct HTTP | ESRI Shapefile | Awaiting representative verification |
| 2 | `boundaries.counties` | Federal | Direct HTTP | ESRI Shapefile | Awaiting representative verification |
| 3 | `boundaries.places` | Federal | Direct HTTP | ESRI Shapefile | Awaiting representative verification |
| 4 | `hydro.wetlands` | Federal | Direct HTTP | GPKG | Awaiting representative verification |
| 5 | `hydro.flowlines` | Federal | Direct HTTP | GPKG | Release HEAD returned 200 with a strong validator and 21,912,902,433 bytes. Full archive and publication remain unverified. |
| 6 | `hydro.waterbodies` | Federal | Direct HTTP | GPKG | Release HEAD returned 200 with a strong validator and 21,912,902,433 bytes. Full archive and publication remain unverified. |
| 7 | `hydro.flood_fema` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 8 | `hydro.flood_ble` | TX | ArcGIS REST | ESRIJSON | Historical pagination failure documented. Awaiting Go verification. |
| 9 | `hydro.stream_segments` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 10 | `hydro.stream_segment_areas` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 11 | `hydro.assessment_units` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 12 | `hydro.assessment_unit_lines` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 13 | `hydro.water_quality_stations` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 14 | `hydro.major_aquifers` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 15 | `hydro.minor_aquifers` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 16 | `hydro.water_planning_regions` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 17 | `hydro.groundwater_management_areas` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 18 | `hydro.groundwater_districts` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 19 | `hydro.river_basins` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 20 | `hydro.major_reservoirs` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 21 | `hydro.edwards_aquifer_zones` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 22 | `hydro.dams` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 23 | `utilities.water_wells` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 24 | `utilities.well_reports` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 25 | `utilities.plugging_reports` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 26 | `soils.map_units` | Federal | WFS | WFS | Shorthand BBOX returned features in a bounded live check. The same hits request omitted a feature count, so full publication remains unverified. |
| 27 | `soils.geology_rock_units` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 28 | `soils.geology_faults` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 29 | `soils.geology_unit_names` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 30 | `soils.quaternary_faults` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 31 | `environment.critical_habitat` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 32 | `environment.critical_habitat_proposed` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 33 | `environment.superfund_sites` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 34 | `environment.risk_index_tracts` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 35 | `environment.ecoregions` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 36 | `energy.transmission_lines_hifld` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 37 | `energy.transmission_lines_txdot` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 38 | `energy.transmission_lines_osm` | TX | Direct HTTP | OSM | Awaiting representative verification |
| 39 | `energy.crez_transmission_lines` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 40 | `energy.substations` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 41 | `energy.power_plants` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 42 | `energy.retail_service_territories` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 43 | `energy.wind_turbines` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 44 | `energy.solar_plants` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 45 | `energy.interstate_pipelines` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 46 | `energy.pipelines_coastal` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 47 | `energy.oilgas_wells_coastal` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 48 | `energy.pipelines` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 49 | `energy.oilgas_wells` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 50 | `energy.oilgas_well_bottoms` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 51 | `energy.oilgas_well_paths` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 52 | `land.rrc_survey` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 53 | `land.rrc_survey_lines` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 54 | `land.rrc_survey_abstracts` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 55 | `land.rrc_survey_labels` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 56 | `land.rrc_base_air_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 57 | `land.rrc_base_cem_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 58 | `land.rrc_base_cem_p` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 59 | `land.rrc_base_cit_p` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 60 | `land.rrc_base_cty_g` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 61 | `land.rrc_base_cty_k` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 62 | `land.rrc_base_gov_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 63 | `land.rrc_base_rail_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 64 | `land.rrc_base_road_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 65 | `land.rrc_base_subd_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 66 | `land.rrc_base_subd_labpt` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 67 | `land.rrc_base_watr_a` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 68 | `land.rrc_base_watr_l` | TX | GoAnywhere | ESRI Shapefile | Awaiting representative verification |
| 69 | `transportation.roads` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 70 | `transportation.functional_classification` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 71 | `transportation.railroads` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 72 | `transportation.special_use_airspace` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 73 | `transportation.military_training_routes` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 74 | `transportation.class_airspace` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 75 | `transportation.airports` | Federal | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 76 | `cultural.nrhp` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 77 | `cultural.nrhp_districts` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 78 | `cultural.markers` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 79 | `cultural.cemeteries` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 80 | `cultural.cemetery_points_txdot` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 81 | `cultural.cemeteries_txdot` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 82 | `cultural.surveyed_resources` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 83 | `cultural.museums` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 84 | `cultural.courthouses` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 85 | `cultural.historic_survey_areas` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 86 | `cultural.historic_trails` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 87 | `cultural.historic_highways` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 88 | `cultural.state_historic_sites` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 89 | `land.coastal_zone` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 90 | `land.psf_lands` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 91 | `land.psf_uplands` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 92 | `land.state_agency_lands` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 93 | `land.misc_easements` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 94 | `land.easement_points` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 95 | `land.pipeline_easements` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 96 | `land.oilgas_leases_active` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 97 | `land.oilgas_leases_inactive` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 98 | `land.oilgas_units_active` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 99 | `land.oilgas_units_inactive` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 100 | `land.pooling_agreements` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 101 | `land.hard_minerals` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 102 | `land.renewable_energy_leases` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 103 | `land.groundwater_leases` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 104 | `land.upland_leases` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 105 | `land.coastal_lease_areas` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 106 | `land.coastal_lease_points` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 107 | `land.submerged_otls` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 108 | `land.submerged_tracts` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 109 | `land.submerged_tract_lines` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 110 | `land.submerged_tract_numbers` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 111 | `land.coastal_boundary_survey` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |
| 112 | `land.critical_erosion_areas` | TX | ArcGIS REST | ESRIJSON | Awaiting representative verification |

### Large file qualification

The observed national archive size of 21,912,902,433 bytes exceeds the 16 GiB development artifact ceiling. The downloader rejects oversized Content-Length headers before consuming the body. The store also bounds streams with unknown lengths. See `TestNationalArchiveLimitBeforeTransfer`. Mark large sources Heavy and qualify one at a time in an isolated environment. Before raising `ATLAS_MAX_ARTIFACT_BYTES`, budget space for the retained archive, extracted members, transformed output and PostGIS staging and indexes. Check `ATLAS_MAX_EXTRACT_BYTES`, `ATLAS_MAX_TRANSFORM_BYTES` and the job deadline separately. A larger job deadline does not extend the worker's two-hour HTTP request timeout.

The worker supports ZIP methods 20 and 93 through the already locked klauspost/compress dependency with a 64 MiB decoder window. Federal file reads use a coarse state extent before exact clipping at publication. Synthetic narrow-polygon tests cover precision loss on conversion. They do not establish the cause of historical provider failures or the capacity needed for an entire release.
