# Verification · 18 December 2026

Scope is [issue 43](https://github.com/MasTec-Geomatics/project-atlas-go/issues/43) on Atlas-Go base `feebb9e58eff6e6d2311d25b12ba90046e801f85f5a83a9e075fa0f4e35da297`. Qualification follows signed foundation commit `8a3c2b6`. No loader, runtime dependency, production configuration, operational database or deployed service changed.

## Evidence and reconciliation

| Check | Result |
| --- | --- |
| [Seed inventory](../../docs/source-inventory.md) | 112 unique legacy IDs, layers, scopes, adapters and formats matched. 24 federal, 88 TX. The [mapping](../exports/atlas-sources.csv) preserves configuration, templates, filters and fixture pointers. |
| [Python baseline](https://github.com/MasTec-Geomatics/Project-Atlas/tree/f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b/api/migrations_reference/versions) | Recovered source literals and helper-generated entries from 2b65b1608073. Applied the two ab6b5931326c renames in research only. Retained old names in history. The b247a19f06ce flag defaults false. No production registry inspected. |
| [SurveyOS baseline](https://github.com/TechSolvd/surveyos-reference/tree/3a53458f857ee934c516a137028b092b350f219c) | 48 US datasets, 69 methods. Pinned digest compares all 85 upstream observations, dates, identifiers and URLs. Excluded other states. Imported labels preserve inherited checks. |
| [Catalog](../exports/datasets.csv) | 377 distinct datasets and 418 methods. Federal 80/107, TX 100/100, MS 197/211. The 351 [citations](../exports/evidence.csv) and 744 [observations](../exports/verification-history.csv) include historical records. 43 sample observations include [seven live publication pilots](../../docs/federal-loader-checks.md). No nationwide coverage claim follows. |
| [County checks](../exports/local-checklist.csv) | 82 distinct Census GEOIDs × 14 topics. 177 partial and 971 open. Three series each have 82 directory entries. [88 comparisons](../exports/tx-ms.csv) cover the Texas seed set. |
| [Proposals](../exports/import-candidates.csv) | Five federal, one TX, 15 MS. All disabled with attribution, rights citations, verified sample references and compatible adapters. Application acceptance and operational authorization remain separate. |

## Reproduction

From research, run the following offline checks with Python 3 and SQLite JSON support.

```sh
python3 scripts/catalog.py check
python3 -m unittest discover -s tests
```

Rebuild requires a complete transaction from `BEGIN;` through `COMMIT;`. An open transaction fails before publication. A retry starts from a fresh temporary database.

The first command verifies integrity, foreign keys, coverage, proposal qualification and schema, creates a temporary database from the migrations and SQL, and compares regenerated outputs from both databases byte for byte. Twenty-six unit tests passed. The SQL export SHA-256 is `ef4fce33087517cd28addb95b492af4046c59ef99c5187d5c175e6b43b9f6a96`. For deliberate changes run the export command before comparison. SQL and CSV use stable table/row and sorted value ordering respectively. JSON orders by coverage, destination and method.

The contract checks are manual pre-release gates outside the application workflow. Run them after changes to the page, registry or proposals. For contract testing use the repository's provisioned Bun and Go environments and isolated Docker on a trusted development host.

```sh
bash tests/check-page.sh
bash tests/check-import.sh
```

The page check uses the actual [Zod declaration](../../web/src/pages/admin/SourceTransfer.tsx). The Go test uses an overlay to compile a test alongside the existing [decoder](../../api/internal/httpapi/source_import.go). It migrates a disposable PostGIS 18-3.6 database and inserts one test provider per hostname. The real registry returned new on preview and application, unchanged on repeat preview and application. Twenty-one persisted revisions retained disabled status and license and attribution text. Template resolution passed. The test does not authenticate through the browser or exercise environment-specific provider policies. The import test runs no acquisition jobs. The separate worker pilots used an isolated registry with the selected proposal enabled.

## Independent review and limits

Independent Codex review compared all 29 tables with reconstruction and checked identity, coverage and disabled source projections. It found that append order could hide a newer check, method labels conflicted with proposal terms, permissions could become stale, destinations were missing and pricing was underdocumented. The inventory now prioritizes check date, proposals require the current sample and policy, method terms and channel match the proposal, and configuration candidates have destinations. [Pricing](../exports/pricing.csv) distinguishes free USM network use from a commercial inquiry. All other unestablished amounts remain unknown. Re-review confirmed that revoking access, policy permissions or sample evidence excludes a proposal. Tests enforce failure on invalid proposals and stale JSON. No outstanding Codex review finding.

The qualification review found older comparison routes and two missing cross-state checks. Updated 17 Texas comparisons across six products and added regression tests against unrelated state substitutions. See the [decision ledger](../exports/dispositions.csv) and [county context](../exports/coverage-context.csv). Reviews and host check results for the exact signed revision are tracked under [issue 43](https://github.com/MasTec-Geomatics/project-atlas-go/issues/43) to avoid self-referential commits. Historical evidence, fixtures and metadata remain insufficient for operational reliance. Local investigation was selective, and geometry, unattended retrieval, actual provider registrations and full acquisition remain unverified.


## Review evidence for the import gate

* [Protocol checks](../tests/test_qualification.py) reject missing query settings, silently discarded file predicates and duplicated disposition joins. The same tests exclude unconfirmed MEMA routes and the historical soils WFS from every JSON file. The SQL export preserves original enabled flags solely for reconciliation.
* Two inherited [2025 places](https://www2.census.gov/geo/tiger/TIGER2025/PLACE/) and [unified district](https://www2.census.gov/geo/tiger/TIGER2025/UNSD/) examples used South Carolina archives. Both directories listed MS, SC and TX. Retain fixed examples only in evidence history and resolve national routes by FIPS. [The import test](../tests/import_test.go.txt) checks the stored 2026 ZIP and internal layer against MS 28 and TX 48 through [Config.Resolve](../../api/internal/registry/config.go).
* [The acquisition adapter](../../api/internal/acquisition/arcgis.go) counts, enumerates distinct object IDs and checks every batch before GDAL conversion. [Multi-page fixture](../../api/internal/acquisition/arcgis_test.go) and [later-page drift and missing WFS counts](../../api/internal/acquisition/catalog_test.go) exercise these controls. No live pagination guarantee follows.
* Migrations contain no row seeds. The SQL data transaction runs after schema creation. Failure closes the temporary connection without committing. The reconstruction test compares each regenerated artifact. The [source inventory](../../docs/source-inventory.md) is tracked in the target repository and the seed identity test validates every row. The current single-line page catalog declaration is included by the parser extraction. The manual page test must be rerun whenever that declaration changes.

The [release tests](../tests/test_release.py) confirm that historical Texas BLE seed 8 never enters the TX package. Its historical query and clipping flag establish no statewide publication guarantee. The only TX proposal is transit. Missing permissions reject validation and disqualify the route in SQL. Migration 005 uses dated policies and matches the inventory ordering of same-day observations. It supersedes the earlier view definitions. The two Texas public-land comparisons resolve method 1313 to dataset 1311, All Public Lands, layer 166. Dataset 1313 is Native American Areas on a different method. The test checks the actual joined title. The export command retires a generated JSON package if its last proposal is withdrawn. Keep manually curated files outside the generated directory.

Both evacuation alternatives remain on hold for authoritative terms. Prior MEMA permission labels were unsupported interpretations, corrected in the working catalog. The original labels are retained in signed revision `de155c9` for audit, with corrections in verification history. No publisher grant was revoked.

## PR 44 evidence checks · 17 December 2026

The new [bridge count](https://services1.arcgis.com/fI7ToVSY6ywRM8Si/arcgis/rest/services/MS_Railroad_Bridges/FeatureServer/0/query?where=1%3D1&returnCountOnly=true&f=json) in observation 1512 repeated the 2,185 result. Its lineage summary comes from [item metadata](https://www.arcgis.com/sharing/rest/content/items/69046820b639406f81b342fab2887b85?f=json) and [service edit metadata](https://services1.arcgis.com/fI7ToVSY6ywRM8Si/arcgis/rest/services/MS_Railroad_Bridges/FeatureServer/0?f=json) recorded separately in observations 1510 and 1511. Observation 1513 supersedes the earlier cemetery scope assumption.

The [failed Verify build](https://github.com/MasTec-Geomatics/project-atlas-go/actions/runs/50156049717) used a floating CodeRabbit bootstrap that now serves the 1.0.0 installer. The [versioned 0.9.9 installer](https://cli.coderabbit.ai/releases/0.9.9/install.sh) downloaded successfully twice. Its SHA-256 was `84e1658cdcf5ec517a4f1ce4d752dea6a01981f33c6f015df8fda4ea641f1046`, matching both the original Dockerfile pin and [signed manifest](https://cli.coderabbit.ai/releases/0.9.9/SHA256SUMS). Both releases' manifests passed ECDSA and ML-DSA-65 verification against the keys from the checksum-pinned installer. The new bootstrap changes bundled version, verifier pins and timer cleanup. Retaining 0.9.9 requires only the versioned URL.

Reproduce the byte check without executing the installer.

```sh
curl -fsSL https://cli.coderabbit.ai/releases/0.9.9/install.sh -o cr-install
echo '84e1658cdcf5ec517a4f1ce4d752dea6a01981f33c6f015df8fda4ea641f1046  cr-install' | sha256sum -c -
```

The no-cache development image build reported `/tmp/cr-install: OK` and installed CLI 0.9.9. Both `just build-dev` and `just versions` passed afterward.
