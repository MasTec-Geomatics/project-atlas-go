# Atlas reference research

Start with the [Mississippi acquisition plan](reports/ms-acquisition-plan.md), [verification report](reports/verification.md), [methodology](methodology.md) and the [federal](reports/review-federal.md), [Texas](reports/review-tx.md) and [Mississippi](reports/review-ms.md) reviews.

The [SQLite catalog](catalog/reference-catalog.sqlite3) is a research artifact. No application service reads it. Its [SQL data](exports/catalog.sql) and migrations reconstruct the database offline. CSV rows join on dataset and method IDs. The [inventory](exports/datasets.csv) represents methods, so count distinct dataset IDs. The [legacy mapping](exports/atlas-sources.csv) and [proposed imports](exports/atlas-sources/) serve different purposes. Only the latter are input for the Sources page.

## Adding a state

1. Follow the [methodology](methodology.md). Use a fresh working catalog and one writer. Insert the state abbreviation as a child of US and load a cited county roster, keeping GEOIDs as text. Store jurisdictional leads separately from statewide or shared federal coverage.
2. Add datasets and access methods with evidence, observations, assessments and permissions. Reuse existing dataset IDs when adding a route. Explicitly track unknowns. Review each operational candidate against the current provider, field, coverage, update, rights and application contracts.
3. For an eligible method, record the verified sample ID and current policy ID in proposal. Use one jurisdiction per proposed method, US for a shared federal source. Supply the exact format and any layer/member, predicate, projected fields, license and credits. Add no live credentials. Projection supports direct files and ArcGIS services in this release. Other adapter kinds require separate export support and contract tests.
4. Run the offline checks and both contract tests. Review the generated SQL, CSV and JSON together. The exporter groups proposals by jurisdiction, including future two-letter states. Export retires withdrawn two-letter and federal packages from the generated directory. A stale file fails check. Renew the proposal evidence after a new observation or policy decision. Keep release and acquisition approvals separate.

The project uses [SurveyOS Reference](https://github.com/TechSolvd/surveyos-reference/tree/3a53458f857ee934c516a137028b092b350f219c) as the source of the adapted offline tools and federal baseline. The repository owner confirmed ownership and authorized this scoped public reuse for issue 43. This does not establish a general license or extend any third-party provider rights.
