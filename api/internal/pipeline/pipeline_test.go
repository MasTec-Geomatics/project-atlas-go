package pipeline

import (
	"context"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestWorkerReusesVerifiedArtifactAndPublishes(t *testing.T) {
	gdal, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required for the pipeline integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("reference"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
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
	if _, err := pool.Exec(ctx, `
		INSERT INTO atlas_etl.datasets (publication_schema, publication_table) VALUES ('hydro', 'streams');
		INSERT INTO atlas_etl.providers (slug, name, request_policy)
		VALUES ('fixture', 'Fixture', '{"allowed_hosts":["unreachable.invalid"]}');
		INSERT INTO atlas_etl.sources (dataset_id, provider_id) VALUES (1, 1);
		INSERT INTO atlas_etl.source_revisions (source_id, revision_number, revision_author, configuration, retrieval_fingerprint, enabled)
		VALUES (1, 1, 'fixture', '{"adapter":"http","endpoint":"https://unreachable.invalid/data","format":"GeoJSON"}',
		    decode(repeat('aa',32),'hex'), true);
		UPDATE atlas_etl.sources SET active_revision_id = 1;
	`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	files, err := artifact.New(filepath.Join(root, "artifacts"), 8192)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = files.Close() }()
	result, err := files.Persist(ctx, strings.NewReader(`{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"fixture"},"geometry":{"type":"Point","coordinates":[-97,31]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pipeline, err := New(pool, files, logger, Limits{
		WorkDir: filepath.Join(root, "work"), OGRBinary: gdal, ExtractBytes: 8192, FeatureBytes: 8192, ArchiveFiles: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Separate pools use independent PostgreSQL sessions, as two worker processes would.
	secondPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer secondPool.Close()
	first, err := pipeline.providerPermit(1, 0)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	secondWorker := &Pipeline{pool: secondPool, logger: logger}
	blocked, stopBlocked := context.WithTimeout(ctx, 30*time.Millisecond)
	_, blockedErr := secondWorker.providerPermit(1, 0)(blocked)
	stopBlocked()
	first(80 * time.Millisecond)
	if blockedErr == nil {
		t.Fatal("second worker acquired an occupied provider slot")
	}
	before := time.Now()
	second, err := secondWorker.providerPermit(1, 0)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second(0)
	if waited := time.Since(before); waited < 50*time.Millisecond {
		t.Fatalf("second worker ignored shared cooldown: %v", waited)
	}

	store, err := execution.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.Submit(ctx, "fixture", []execution.Request{{DatasetID: 1, State: "TX"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := pipeline.saveCheckpoint(ctx, execution.Run{ID: ids[0]}, source{revision: 1}, result); err != nil {
		t.Fatal(err)
	}

	worker, err := execution.NewWorker(pool, logger, time.Minute, 1, pipeline.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	}()
	wait, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		var status string
		if err := pool.QueryRow(wait, "SELECT status FROM atlas_etl.executions WHERE id = $1", ids[0]).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "succeeded" {
			break
		}
	}
	var published bool
	err = pool.QueryRow(wait, `
		SELECT EXISTS (SELECT 1 FROM hydro.streams_tx WHERE name = 'fixture' AND ST_SRID(geom) = 4326)
		  AND EXISTS (SELECT 1 FROM atlas_etl.stage_runs WHERE execution_id = $1 AND stage = 'extract'
		      AND status = 'succeeded' AND output->>'reused' = 'true')
		  AND EXISTS (SELECT 1 FROM atlas_etl.publications WHERE execution_id = $1 AND row_count = 1)
	`, ids[0]).Scan(&published)
	if err != nil || !published {
		t.Fatalf("worker publication could not be verified: %v %v", published, err)
	}
}
