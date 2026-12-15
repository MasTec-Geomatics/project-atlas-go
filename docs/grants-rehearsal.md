# Reference publication grants and restore rehearsal

[Issue #26](https://github.com/MasTec-Geomatics/project-atlas-go/issues/26) covers consumer access across a Go refresh of an inherited layer. Run the [isolated test](../api/internal/spatial/grants_test.go) with Docker available.

```bash
cd api
go test -race -count=1 -v -run '^TestOGRLegacyGrantRestore$' ./internal/spatial
```

The same test runs under `just test-integration`. Check the named QGIS subtest in verbose output. A host without `qgis_process` skips only that subtest. The read uses headless QGIS with Python and plugins disabled, a temporary profile and a disposable PostgreSQL reader login.

## What the test exercises

1. A disposable PostGIS cluster starts with synthetic legacy grants modeled on the Python [reference migration](https://github.com/MasTec-Geomatics/Project-Atlas/blob/f9ecbeffbfdd7888c0f72036a7f2966cd1cf532b/api/migrations_reference/versions/2b65b1608073_reference_database.py). A restricted table, a Texas view with an explicit column list, an Oklahoma row and a downstream SQL view represent existing consumers.
2. The test runs `pg_dump` and `pg_restore` inside the cluster, applies the reference migrations, approves only the restored fixture table and Texas view by OID, then stages and publishes a replacement Texas feature. The provider adds a column. The restricted projection stays fixed.
3. A second dump and restore exercises post-refresh reads. At each checkpoint the test creates a future table under the fixture owner in each of the ten publication schemas. It checks schema usage, read-only access and each maintainer DML privilege separately. It verifies that the staging data, restricted column, new field and private worker schemas remain inaccessible to the fixture reader.
4. The reader queries the Texas and downstream views and the unchanged Oklahoma row. QGIS exports the restored Texas feature to temporary GeoJSON. The test checks its visible attributes and WGS84 coordinates.

## Owner checks before cutover

The fixture uses one cluster, so roles and memberships survive both logical restores. A database dump alone does not transfer those roles to a new cluster. An authorized owner must verify group membership, object ownership and default privileges for the actual role that creates each future relation. This rehearsal uses the fixture owner for publication. It does not provision production roles or prove that the deployed worker has the right permissions.

After a restore, record and review object identities again before permitting writes. Stored OIDs can change. The second restore tests reads only. Follow the [cutover runbook](cutover-runbook.md#approve-inherited-publication-targets) for approval. Verify actual QGIS projects, styles, TLS, dependent views, licensed fields and restoration times with an authorized representative backup before release.
