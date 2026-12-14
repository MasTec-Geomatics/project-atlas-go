package pipeline

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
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
	limits := Limits{
		WorkDir: filepath.Join(root, "work"), OGRBinary: gdal, ExtractBytes: 8192, FeatureBytes: 8192, ArchiveFiles: 10,
	}
	t.Run("provider budget leaves database writes available", func(t *testing.T) {
		cfg := pool.Config()
		cfg.MaxConns = 1
		small, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer small.Close()
		worker, err := New(ctx, small, files, logger, limits)
		if err != nil {
			t.Fatal(err)
		}
		defer worker.Close()
		release, err := worker.ProviderPermit(1, 0)(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer release(0)
		write, cancelWrite := context.WithTimeout(ctx, time.Second)
		defer cancelWrite()
		if _, err := small.Exec(write, "UPDATE atlas_etl.providers SET name = name WHERE id = 1"); err != nil {
			t.Fatalf("active provider permit blocked worker writes: %v", err)
		}
		wait, cancelWait := context.WithTimeout(ctx, 30*time.Millisecond)
		defer cancelWait()
		if stop, err := worker.ProviderPermit(1, 0)(wait); err == nil {
			stop(0)
			t.Fatal("duplicate permit granted")
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting for a permit lost deadline: %v", err)
		}
		release(0)
		again, cancelAgain := context.WithTimeout(ctx, time.Second)
		defer cancelAgain()
		stop, err := worker.ProviderPermit(1, 0)(again)
		if err != nil {
			t.Fatal(err)
		}
		stop(0)
	})
	pipeline, err := New(ctx, pool, files, logger, limits)
	if err != nil {
		t.Fatal(err)
	}
	defer pipeline.Close()
	// Separate pools use independent PostgreSQL sessions, as two worker processes would.
	secondPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer secondPool.Close()
	first, err := pipeline.ProviderPermit(1, 0)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	secondWorker := &Pipeline{providerPool: secondPool, logger: logger}
	blocked, stopBlocked := context.WithTimeout(ctx, 30*time.Millisecond)
	unexpected, blockedErr := secondWorker.ProviderPermit(1, 0)(blocked)
	stopBlocked()
	if unexpected != nil {
		unexpected(0)
	}
	first(80 * time.Millisecond)
	if !errors.Is(blockedErr, context.DeadlineExceeded) {
		t.Fatalf("expected deadline waiting for occupied provider slot, got %v", blockedErr)
	}
	before := time.Now()
	second, err := secondWorker.ProviderPermit(1, 0)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second(0)
	if waited := time.Since(before); waited < 50*time.Millisecond {
		t.Fatalf("second worker ignored shared cooldown: %v", waited)
	}

	if _, err := pool.Exec(ctx, `
		CREATE TABLE boundaries.states (state text, geom geometry(Geometry,4326));
		INSERT INTO boundaries.states VALUES ('TX', ST_MakeEnvelope(-100,28,-99,29,4326));
	`); err != nil {
		t.Fatal(err)
	}
	partitions, err := pipeline.partitions(ctx, "TX")
	if err != nil || len(partitions) < 4 || len(partitions) > 9 {
		t.Fatalf("unexpected state WFS partitions: %v %v", partitions, err)
	}
	store, err := execution.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.Submit(ctx, "fixture", []execution.Request{{DatasetID: 1, State: "TX"}})
	if err != nil {
		t.Fatal(err)
	}
	cachedSource := source{revision: 1, config: registry.Config{Retrieval: registry.Retrieval{
		Adapter: registry.DirectHTTP, Endpoint: "https://unreachable.invalid/data",
	}}}
	if err := pipeline.saveCheckpoint(ctx, execution.Run{ID: ids[0]}, cachedSource, acquired{Artifact: result, etag: `"installed"`}); err != nil {
		t.Fatal(err)
	}
	for _, verdict := range []string{"unchanged", "changed"} {
		cached, ok := pipeline.reuseHTTP(ctx, pipelinedb.New(pool), func(_ context.Context, endpoint, etag string) (acquisition.HTTPVersion, error) {
			if endpoint != cachedSource.config.Endpoint || etag != `"installed"` {
				t.Fatalf("incorrect cache validation target or ETag")
			}
			return acquisition.HTTPVersion{ETag: etag, Change: verdict}, nil
		}, cachedSource)
		if ok != (verdict == "unchanged") || ok && cached.Artifact != result {
			t.Fatalf("unexpected cache result for %s: %+v, %v", verdict, cached, ok)
		}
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
