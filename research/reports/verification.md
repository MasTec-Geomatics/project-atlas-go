# Verification · 17 December 2026

Scope is [issue 43](https://github.com/MasTec-Geomatics/project-atlas-go/issues/43) on Atlas-Go base `feebb9e58eff6e6d2311d25b12ba90046e801f85f5a83a9e075fa0f4e35da297`. Qualification follows signed foundation commit `8a3c2b6`. No loader, runtime dependency, production configuration, operational database or deployed service changed.

## Evidence and reconciliation

| Check | Result |
| --- | --- |
| [Seed inventory](../../docs/source-inventory.md) | 112 unique legacy IDs, layers, scopes, adapters and formats matched. 24 federal, 88 TX. The [mapping](../exports/atlas-sources.csv) preserves configuration, templates, filters and fixture pointers. |
| [Python baseline](https://github.com/MasTec-Geomatics/Project-Atlas/tree/f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b/api/migrations_reference/versions) | Recovered source literals and helper-generated entries from 2b65b1608073. Applied the two ab6b5931326c renames in research only. Retained old names in history. The b247a19f06ce flag defaults false. No production registry inspected. |
| [SurveyOS baseline](https://github.com/TechSolvd/surveyos-reference/tree/3a53458f857ee934c516a137028b092b350f219c) | 48 US datasets, 69 methods. Pinned digest compares all 85 upstream observations, dates, identifiers and URLs. Excluded other states. Imported labels preserve inherited checks. |
| [Catalog](../exports/datasets.csv) | 377 distinct datasets and 414 methods. Federal 80/103, TX 100/100, MS 197/211. The 328 [citations](../exports/evidence.csv) and 711 [observations](../exports/verification-history.csv) include historical records. 32 sample observations cover count, range or attribute requests. None establishes a full acquisition. |
| [County checks](../exports/local-checklist.csv) | 82 distinct Census GEOIDs × 14 topics. 177 partial and 971 open. Three series each have 82 directory entries. [88 comparisons](../exports/tx-ms.csv) cover the Texas seed set. |
| [Proposals](../exports/import-candidates.csv) | One federal, one TX, 17 MS. All disabled with attribution, rights citations, verified sample references and compatible adapters. Application acceptance and operational authorization remain separate. |

## Reproduction

From research, run the following offline checks with Python 3 and SQLite JSON support.

```sh
python3 scripts/catalog.py check
python3 -m unittest discover -s tests
```

The first command verifies integrity, foreign keys, coverage, proposal qualification and schema, creates a temporary database from the migrations and SQL, and compares regenerated outputs from both databases byte for byte. Fourteen unit tests passed. The SQL export SHA-256 is `8bbd0cfc4f59ab0d02a9230fd088d5e9a181ee41593bac1e645739e2419dee09`. For deliberate changes run the export command before comparison. SQL and CSV use stable table/row and sorted value ordering respectively. JSON orders by coverage, destination and method.

For contract testing use the repository's provisioned Bun and Go environments and isolated Docker on a trusted development host.

```sh
bash tests/check-page.sh
bash tests/check-import.sh
```

The page check uses the actual [Zod declaration](../../web/src/pages/admin/SourceTransfer.tsx). The Go test uses an overlay to compile a test alongside the existing [decoder](../../api/internal/httpapi/source_import.go). It migrates a disposable PostGIS 18-3.6 database and inserts one test provider per hostname. The real registry returned new on preview and application, unchanged on repeat preview and application. Nineteen persisted revisions retained disabled status and license and attribution text. Template resolution passed. The test does not authenticate through the browser or exercise environment-specific provider policies. No acquisition jobs ran.

## Independent review and limits

Independent Codex review compared all 29 tables with reconstruction and checked identity, coverage and disabled source projections. It found that append order could hide a newer check, method labels conflicted with proposal terms, permissions could become stale, destinations were missing and pricing was underdocumented. The inventory now prioritizes check date, proposals require the current sample and policy, method terms and channel match the proposal, and configuration candidates have destinations. [Pricing](../exports/pricing.csv) distinguishes free USM network use from a commercial inquiry. All other unestablished amounts remain unknown. Re-review confirmed that revoking access, policy permissions or sample evidence excludes a proposal. Tests enforce failure on invalid proposals and stale JSON. No outstanding Codex review finding.

The qualification review found older comparison routes and two missing cross-state checks. Updated 17 Texas comparisons across six products and added regression tests against unrelated state substitutions. See the [decision ledger](../exports/dispositions.csv) and [county context](../exports/coverage-context.csv). Reviews and host check results for the exact signed revision are tracked under [issue 43](https://github.com/MasTec-Geomatics/project-atlas-go/issues/43) to avoid self-referential commits. Historical evidence, fixtures and metadata remain insufficient for operational reliance. Local investigation was selective, and geometry, unattended retrieval, actual provider registrations and full acquisition remain unverified.
