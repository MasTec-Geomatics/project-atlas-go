package monitor

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor/monitordb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestProbeKeySeparatesPolicies(t *testing.T) {
	const url = "https://data.example.org/files"
	revision := execution.RevisionSnapshot{ProviderID: 1, RequestPolicy: []byte("a")}
	key := probeKey(revision, url)
	revision.RevisionID = 100
	if !bytes.Equal(key, probeKey(revision, url)) || bytes.Equal(key, probeKey(revision, url+"/other")) {
		t.Fatal("wrong resource identity")
	}
	revision.RequestPolicy = []byte("b")
	if bytes.Equal(key, probeKey(revision, url)) {
		t.Fatal("reused old request policy")
	}
}

func TestSourceVersionScan(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("reference"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := container.Terminate(ctx); err != nil {
			t.Error(err)
		}
	})
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, migrations.Reference, dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const layer = "hydro.streams"
	const endpoint = "https://data.example.org/file"
	_, err = registry.NewStore(pool).ImportLegacy(ctx, "fixture", []registry.LegacySource{
		{ID: 1, Layer: layer, AccessType: "file", URL: endpoint, Format: "GPKG", Enabled: true},
		{ID: 2, Layer: layer, AccessType: "service", URL: endpoint + "/query", Format: "ESRIJSON", Enabled: true},
		{ID: 3, Layer: layer, AccessType: "share", URL: endpoint + "/share", FileName: "sample.zip", Format: "ESRI Shapefile", Enabled: true},
		{ID: 4, Layer: layer, AccessType: "file", URL: endpoint, Format: "GeoJSON", Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	queue, err := execution.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	_, err = queue.Submit(ctx, "fixture", []execution.Request{{DatasetID: 1, State: "TX"}, {DatasetID: 1, State: "IL", FederalOnly: true}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `
 UPDATE atlas_etl.executions SET status='succeeded', finished_at=now();
 INSERT INTO atlas_etl.publications(execution_id,dataset_id,state,row_count) SELECT id,dataset_id,state,1 FROM atlas_etl.executions;
 INSERT INTO atlas_etl.artifacts(digest,size_bytes,manifest) VALUES (decode(repeat('ab',32),'hex'),1,'{}');
 INSERT INTO atlas_etl.artifact_checkpoints(execution_id,source_revision_id,artifact_digest,strong_etag,last_modified)
 SELECT e.id, es.source_revision_id,decode(repeat('ab',32),'hex'),
 CASE WHEN es.ordinal=1 THEN CASE WHEN e.state='TX' THEN '"old"' ELSE '"same"' END END,
 CASE WHEN es.ordinal=4 THEN '2024-02-23 15:25:36+00'::timestamptz END
 FROM atlas_etl.executions e JOIN atlas_etl.execution_sources es ON es.execution_id=e.id WHERE es.ordinal IN (1,4);
 `)
	if err != nil {
		t.Fatal(err)
	}
	recent, err := executiondb.New(pool).RecentExecutions(ctx)
	if err != nil || len(recent) != 2 {
		t.Fatalf("recent %v: %v", recent, err)
	}
	for _, row := range recent {
		want := map[string]string{"TX": `"old"`, "IL": `"same"`}[row.State] + "; ; Fri, 23 Feb 2024 15:25:36 GMT"
		if row.SourceVersion != want {
			t.Fatalf("ordered validators %q want %q", row.SourceVersion, want)
		}
	}
	checks, err := New(pool)
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	w := worker{checks: checks, policy: acquisition.Policy{Attempts: 1, RequestTimeout: time.Second, InitialBackoff: time.Second, MaxBackoff: time.Second}, permits: func(int64, time.Duration) acquisition.Permit {
		return func(context.Context) (func(time.Duration) error, error) {
			attempts++
			return nil, &acquisition.Failure{Kind: acquisition.ProviderBudget}
		}
	}}
	batch, err := checks.Submit(ctx, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	targets, err := checks.q.PendingTargets(ctx, batch)
	if err != nil || len(targets) != 2 {
		t.Fatalf("targets %v: %v", targets, err)
	}
	for _, target := range targets {
		result, err := w.check(ctx, batch, target)
		if err != nil || !result.FailureCategory.Valid {
			t.Fatalf("unavailable %v: %v", result, err)
		}
	}
	if attempts != 1 {
		t.Fatalf("expected one attempt for duplicate resource, got %d", attempts)
	}
	if err := checks.q.CompleteBatch(ctx, monitordb.CompleteBatchParams{ID: batch, Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	batch, err = checks.Submit(ctx, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	target := targets[0]
	sources, ok, err := checks.current(ctx, target.DatasetID, target.State, target.FederalOnly, target.ConfigurationSnapshot)
	if err != nil || !ok {
		t.Fatalf("incompatible source %v", err)
	}
	// Resume after another worker persisted the headers but before observations.
	err = checks.q.SaveBatchProbe(ctx, monitordb.SaveBatchProbeParams{BatchID: batch, ResourceDigest: probeKey(sources[0], endpoint), StrongEtag: `"same"`, LastModified: pgtype.Timestamptz{Time: time.Date(2024, 2, 23, 15, 25, 36, 0, time.UTC), Valid: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range targets {
		result, err := w.check(ctx, batch, target)
		want := map[string]string{"TX": "changed", "IL": "unchanged"}[target.State]
		if err != nil || result.VersionState != want || result.Availability != "available" || attempts != 1 {
			t.Fatalf("resumed scan %s: %v %v", target.State, result, err)
		}
		result.BatchID, result.ExecutionID = batch, target.ID
		if err := checks.q.RecordObservation(ctx, result); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := checks.Summary(ctx)
	if err != nil || summary.Checked != 2 || len(summary.Updates) != 1 || summary.Updates[0].State != "TX" {
		t.Fatalf("summary %+v %v", summary, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE atlas_etl.sources SET retired_at=now() WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	summary, err = checks.Summary(ctx)
	if err != nil || summary.Unchecked != 2 || len(summary.Updates) != 0 {
		t.Fatalf("stale summary %+v %v", summary, err)
	}
}
