# Implementation status

The verified Python reference revision is `f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b`. The Go work lives on the local `implementation/go-parity` branch. The [parity matrix](parity-matrix.md) tracks supported behavior, evidence and gaps.

| Phase | Status | Exit evidence required |
| --- | --- | --- |
| 0 Governance | Complete | Accepted tooling confirmed, delegated authority recorded and open decisions reclassified. Local commit `080e3ba`. |
| Baseline | Verified contract and suites | 334 Python backend tests and 27 frontend tests passed using isolated fixtures. Runtime OpenAPI and initial responses captured. Per-source live verification remains open. |
| 1 Foundation | In progress | API, separate pools, health, readiness, Go generation, CI and local observability verified. Separate Goose and River migrations verified in Testcontainers. The migration, worker, API and frontend containers run locally through Traefik. |
| 2 Durable execution | In progress | PostGIS tests verify transactional River batch submission, scope exclusion, revision selection and queued cancellation. A River worker harness verifies running cancellation, transactional completion and rollback with a PostGIS fixture. Worker publication from a verified checkpoint and authorized load endpoints are wired. Terminal River jobs reconcile orphaned execution rows. Full worker restart and end-to-end progress verification remain open. |
| 3 Source registry | In progress | Typed source validation, immutable revisions, stale-edit rejection and attributed rollback verified. Clerk signature validation and Atlas RBAC protect the compatible catalog read endpoints. The browser supports catalog browsing and authorized source add/edit. Dedicated provider/dataset administration, inspections and scheduling remain open. |
| 4 Acquisition | In progress | Direct HTTP, ArcGIS paging, managed-share sessions, WFS response completeness, artifact integrity and shared provider budgets have fixture coverage. The worker supports HTTP, ArcGIS and county share plans. HTTP artifact reuse across runs requires the same source revision, endpoint and a verified strong ETag. WFS partitioning and feature deduplication have GDAL/PostGIS fixture evidence. The live USDA hits response omits the feature count required to verify completeness. Broader live capabilities and concurrent first-miss deduplication remain open. |
| 5 Processing | In progress | ZIP selection, GDAL CRS transformation, PostGIS staging, clipping, dynamic fields, state views and transactional publication verified with fixtures. Representative provider and QGIS verification remain open. |
| 6 Monitoring | Pending | Verify provider health, source version and installed validity separately. Exercise manual and scheduled refresh. |
| 7 Frontend | In progress | Inherited load page, navigation, date preferences and not-found handling are ported. The source catalog is browsable. Add/edit source forms are wired. Source checks, advanced configuration and a signed-in browser rehearsal remain open. |
| 8 Source inventory | Seed rehearsal verified | Imported and re-imported 112 Python seed definitions in isolated PostGIS. See [Source inventory](source-inventory.md). Live provider and production inventory verification remain open. |
| 9 Release preparation | In progress | Local image build and Compose smoke tests passed. The [cutover and rollback runbook](cutover-runbook.md) and [readiness record](release-readiness.md) document the remaining migration and QGIS verification. |

Production inventory, licensing and egress evidence, role assignments, and hosting and retention decisions remain open. No production migration or deployment is authorized by the parity assignment.
