# Python reference history rehearsal

[Issue #25](https://github.com/MasTec-Geomatics/project-atlas-go/issues/25) covers the history step in the [cutover runbook](cutover-runbook.md). The rehearsal uses synthetic records matching the Python public models at `f9ecbeff` in an isolated PostGIS container. It requires no account, live provider, development database or production data.

Run `just test-integration` or use the focused test from the repository root.

```sh
cd api
go test -race -count=1 -run '^TestLegacyHistory$' ./internal/migrations
```

## What the migration preserves

Reference migration 22 creates read-only views for the Python history tables present when Goose first applies the migration. The original tables remain authoritative. The views reflect later changes to the originals and depend on the projected columns. Rehearse any later Alembic change against those dependencies. A clean Go database needs neither legacy table. Restore an authorized Python baseline **before** running the migration on a separate candidate. Running Goose again skips already applied versions.

| Original table | Historical view | Evidence |
| --- | --- | --- |
| `public.load_runs` | `atlas_etl.legacy_load_runs` | Original load ID, layer, state, federal-only flag, status, stage, progress, counts, times, version, retrieval signature and error presence |
| `public.source_checks` | `atlas_etl.legacy_source_checks` | Original check ID, layer, state, check time, installed and observed versions, retrieval signature, historical update decision and error presence |

Both views enforce caller privileges on the underlying tables and omit free-form errors. The original IDs identify those records for an authorized investigation. The migration grants no new reader access.

## Interpretation and limits

Python records no load ID or mode on a source check. Matching timestamps, versions or signatures alone cannot prove that a check describes a particular publication. Missing signatures and versions remain null. Historical flags never queue work, and even a successful legacy load creates no Go publication. Go load and update APIs continue to use their own verified execution and publication records. No history is copied into River.

The test applies migrations twice, compares the original evidence with the projections, and checks write protection, caller privileges and separation from current work. A restored production inventory, access review and operator acceptance still require separate authorization.
