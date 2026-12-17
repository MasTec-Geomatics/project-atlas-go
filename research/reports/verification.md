# Verification · 17 December 2026

Scope is [issue 43](https://github.com/MasTec-Geomatics/project-atlas-go/issues/43) on Atlas-Go base `552bc443ce4449c66e602b316cd0b47b8f48099d22137966a84c466fd6b0de02`. The working files have no signed release revision. No loader, runtime dependency, production configuration, operational database or deployed service changed.

## Evidence and reconciliation

| Check | Result |
| --- | --- |
| [Seed inventory](../../docs/source-inventory.md) | 112 unique legacy IDs, layers, scopes, adapters and formats matched. 24 federal, 88 TX. The [mapping](../exports/atlas-sources.csv) preserves configuration, templates, filters and fixture pointers. |
| [Python baseline](https://github.com/MasTec-Geomatics/Project-Atlas/tree/f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b/api/migrations_reference/versions) | Recovered source literals and helper-generated entries from 2b65b1608073. Applied the two ab6b5931326c renames in research only. Retained old names in history. The b247a19f06ce flag defaults false. No production registry inspected. |
| [SurveyOS baseline](https://github.com/TechSolvd/surveyos-reference/tree/3a53458f857ee934c516a137028b092b350f219c) | 48 US datasets, 69 methods. Pinned digest compares all 85 upstream observations, dates, identifiers and URLs. Excluded other states. Imported labels preserve inherited checks. |
| [Catalog](../exports/datasets.csv) | 377 distinct datasets and 400 methods. Federal 80/103, TX 100/100, MS 197/197. The 265 [citations](../exports/evidence.csv) and 643 [observations](../exports/verification-history.csv) include historical records. Eight sample observations cover count, range or attribute requests. None establishes a full acquisition. |
| [County checks](../exports/local-checklist.csv) | 82 distinct Census GEOIDs × 14 topics. 177 partial and 971 open. Three series each have 82 directory entries. [88 comparisons](../exports/tx-ms.csv) cover the Texas seed set. |
| [Proposals](../exports/import-candidates.csv) | One federal, one TX, two MS. All disabled with attribution, rights citations, verified sample references and compatible adapters. Application acceptance and operational authorization remain separate. |

## Reproduction

From research, run the following offline checks with Python 3 and SQLite JSON support.

```sh
python3 scripts/catalog.py check
python3 -m unittest discover -s tests
```

The first command verifies integrity, foreign keys, coverage, proposal qualification and schema, creates a temporary database from the migrations and SQL, and compares regenerated outputs from both databases byte for byte. Nine unit tests passed. The SQL export SHA-256 is `eddf1d4540bf913c452a2460229a87483bcdf0c1176d6187cad3ea00d1e37e4f`. For deliberate changes run the export command before comparison. SQL and CSV use stable table/row and sorted value ordering respectively. JSON orders by coverage, destination and method.

For contract testing use the repository's provisioned Bun and Go environments and isolated Docker on a trusted development host.

```sh
bash tests/check-page.sh
bash tests/check-import.sh
```

The page check uses the actual [Zod declaration](../../web/src/pages/admin/SourceTransfer.tsx). The Go test uses an overlay to compile a test alongside the existing [decoder](../../api/internal/httpapi/source_import.go). It migrates a disposable PostGIS 18-3.6 database and inserts one test provider per hostname. The real registry returned new on preview and application, unchanged on repeat preview and application. Four persisted revisions retained disabled status and license and attribution text. Template resolution passed. The test does not authenticate through the browser or exercise environment-specific provider policies. No acquisition jobs ran.

## Independent review and limits

Independent Codex review compared all 29 tables with reconstruction and checked identity, coverage and disabled source projections. It found that append order could hide a newer check, method labels conflicted with proposal terms, permissions could become stale, destinations were missing and pricing was underdocumented. The inventory now prioritizes check date, proposals require the current sample and policy, method terms and channel match the proposal, and configuration candidates have destinations. [Pricing](../exports/pricing.csv) distinguishes free USM network use from a commercial inquiry. All other unestablished amounts remain unknown. Re-review confirmed that revoking access, policy permissions or sample evidence excludes a proposal. Tests enforce failure on invalid proposals and stale JSON. No outstanding Codex review finding.

Outstanding release gates include signed commits, host verification and independent Claude and CodeRabbit review under the [quality gates](../../docs/quality-gates.md). Claude requires a clean committed diff. The CodeRabbit included-usage check failed and no paid review was requested. No push or PR. Earlier historical evidence, configuration fixtures and metadata are insufficient for operational reliance. Direct local investigation remains selective and the [coverage queue](../exports/coverage-gaps.csv) stays open. No claim of exhaustive historical issue coverage, current geometry, unrestricted automation, verified pricing outside the cited scope or production readiness.
