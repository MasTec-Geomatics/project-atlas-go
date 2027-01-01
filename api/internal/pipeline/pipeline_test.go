package pipeline

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
	"github.com/jackc/pgx/v5"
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
	result, err := files.Persist(ctx, strings.NewReader(`{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"fixture"},"geometry":{"type":"Point","coordinates":[-99.5,28.5]}},{"type":"Feature","properties":{"name":"outside"},"geometry":{"type":"Point","coordinates":[-97,31]}}]}`))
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
		defer func() { _ = release(0) }()
		write, cancelWrite := context.WithTimeout(ctx, time.Second)
		defer cancelWrite()
		if _, err := small.Exec(write, "UPDATE atlas_etl.providers SET name = name WHERE id = 1"); err != nil {
			t.Fatalf("active provider permit blocked worker writes: %v", err)
		}
		wait, cancelWait := context.WithTimeout(ctx, 30*time.Millisecond)
		defer cancelWait()
		if stop, err := worker.ProviderPermit(1, 0)(wait); err == nil {
			_ = stop(0)
			t.Fatal("duplicate permit granted")
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting for a permit lost deadline: %v", err)
		}
		if err := release(0); err != nil {
			t.Fatal(err)
		}
		again, cancelAgain := context.WithTimeout(ctx, time.Second)
		defer cancelAgain()
		stop, err := worker.ProviderPermit(1, 0)(again)
		if err != nil {
			t.Fatal(err)
		}
		_ = stop(0)
	})
	pipeline, err := New(ctx, pool, files, logger, limits)
	if err != nil {
		t.Fatal(err)
	}
	defer pipeline.Close()
	// Separate pools use independent PostgreSQL sessions, as two worker processes would.
	cfg := pool.Config()
	cfg.MaxConns = 1
	secondPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	first, err := pipeline.ProviderPermit(1, 0)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cooldownCtx, stopCooldown := context.WithCancel(context.Background())
	secondWorker := &Pipeline{providerPool: secondPool, logger: logger, cooldownCtx: cooldownCtx, stopCooldown: stopCooldown}
	defer secondWorker.Close()
	defer func() { _ = first(0) }()
	if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.providers(slug,name) VALUES ('other','Other')"); err != nil {
		t.Fatal(err)
	}
	t.Run("an unrelated provider can acquire while another waits", func(t *testing.T) {
		wait, cancel := context.WithTimeout(ctx, 3*time.Second)
		done := make(chan error, 1)
		before := secondPool.Stat().AcquireCount()
		go func() {
			release, err := secondWorker.ProviderPermit(1, 0)(wait)
			if err == nil {
				_ = release(0)
			}
			done <- err
		}()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}()
		for secondPool.Stat().AcquireCount() == before && wait.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		free, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		release, err := secondWorker.ProviderPermit(2, 0)(free)
		if err != nil {
			t.Fatal(err)
		}
		if err := release(0); err != nil {
			t.Fatal(err)
		}
	})
	blocked, stopBlocked := context.WithTimeout(ctx, 30*time.Millisecond)
	unexpected, blockedErr := secondWorker.ProviderPermit(1, 0)(blocked)
	stopBlocked()
	if unexpected != nil {
		_ = unexpected(0)
	}
	if err := first(time.Hour); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(blockedErr, context.DeadlineExceeded) {
		t.Fatalf("expected deadline waiting for occupied provider slot, got %v", blockedErr)
	}
	cooldown, end := context.WithTimeout(ctx, 100*time.Millisecond)
	defer end()
	if release, err := secondWorker.ProviderPermit(1, 0)(cooldown); err == nil {
		_ = release(0)
		t.Fatal("cooldown ignored")
	} else if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE atlas_etl.provider_budgets SET next_request_at=now()-interval '1 second' WHERE provider_id=1"); err != nil {
		t.Fatal(err)
	}
	next, endNext := context.WithTimeout(ctx, time.Second)
	defer endNext()
	second, err := secondWorker.ProviderPermit(1, 0)(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := second(0); err != nil {
		t.Fatal(err)
	}
	t.Run("discarding an unlocked session does not require another download", func(t *testing.T) {
		conn, err := secondPool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := secondWorker.releaseProvider(conn, 1)(0); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("failed cooldown write reaches caller", func(t *testing.T) {
		release, err := secondWorker.ProviderPermit(1, 0)(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = release(0) }()
		if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.provider_budgets ADD CONSTRAINT fail_cooldown CHECK(false) NOT VALID"); err != nil {
			t.Fatal(err)
		}
		var failure *acquisition.Failure
		if err := release(time.Hour); !errors.As(err, &failure) || failure.Kind != acquisition.ProviderBudget {
			t.Fatalf("cooldown error: %v", err)
		}
		probe, stop := context.WithTimeout(ctx, 150*time.Millisecond)
		defer stop()
		if granted, err := pipeline.ProviderPermit(1, 0)(probe); err == nil {
			_ = granted(0)
			t.Error("cooldown released early")
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error instead of shared wait: %v", err)
		}
		secondWorker.stopCooldown()
		drain, stopDrain := context.WithTimeout(ctx, 2*time.Second)
		defer stopDrain()
		if err := secondPool.Ping(drain); err != nil {
			t.Fatalf("stopped cooldown did not release session: %v", err)
		}
		if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.provider_budgets DROP CONSTRAINT fail_cooldown"); err != nil {
			t.Fatal(err)
		}
		afterShutdown, stopProbe := context.WithTimeout(ctx, 200*time.Millisecond)
		defer stopProbe()
		if granted, err := pipeline.ProviderPermit(1, 0)(afterShutdown); err == nil {
			_ = granted(0)
			t.Fatal("lost cooldown on handoff")
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		var protected bool
		if err := pool.QueryRow(ctx, "SELECT NOT request_pending AND next_request_at > clock_timestamp() + interval '47 hours' FROM atlas_etl.provider_budgets WHERE provider_id=1").Scan(&protected); err != nil || !protected {
			t.Fatalf("missing durable handoff cooldown: %v", err)
		}
		if _, err := pool.Exec(ctx, "UPDATE atlas_etl.provider_budgets SET next_request_at=now() WHERE provider_id=1"); err != nil {
			t.Fatal(err)
		}
	})

	if _, err := pool.Exec(ctx, `
		CREATE TABLE boundaries.states (state text, geom geometry(Geometry,4326));
		INSERT INTO boundaries.states VALUES ('TX', ST_MakeEnvelope(-100,28,-99,29,4326));
	`); err != nil {
		t.Fatal(err)
	}
	partitions, err := wfsPartitions(ctx, pool, "TX")
	if err != nil || len(partitions) < 4 || len(partitions) > 9 {
		t.Fatalf("unexpected state WFS partitions: %v %v", partitions, err)
	}
	t.Run("WFS publication fences the grid even when state bounds stay fixed", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `
			INSERT INTO boundaries.states VALUES ('RI',
				ST_GeomFromText('POLYGON((0 0,1 0,1 0.5,0.5 0.5,0.5 1,0 1,0 0))',4326))
		`); err != nil {
			t.Fatal(err)
		}
		grid, err := wfsPartitions(ctx, tx, "RI")
		if err != nil || len(grid) != 3 {
			t.Fatalf("initial grid %v: %v", grid, err)
		}
		planned := []source{{revision: 1}}
		for _, revision := range []int64{2, 3} {
			for _, cell := range grid {
				planned = append(planned, source{revision: revision, bounds: &cell})
			}
		}
		if err := confirmWFSPartitions(ctx, tx, "RI", planned); err != nil {
			t.Fatal(err)
		}
		var acquired bool
		if err := pool.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtext('boundaries.states'))").Scan(&acquired); err != nil || acquired {
			t.Fatalf("state writer acquired lock during publication: %t, %v", acquired, err)
		}
		planned[1], planned[2] = planned[2], planned[1]
		if err := confirmWFSPartitions(ctx, tx, "RI", planned); !errors.Is(err, spatial.ErrValidation) {
			t.Fatalf("reordered first revision: %v", err)
		}
		planned[1], planned[2] = planned[2], planned[1]
		if _, err := tx.Exec(ctx, "UPDATE boundaries.states SET geom=ST_MakeEnvelope(0,0,1,1,4326) WHERE state='RI'"); err != nil {
			t.Fatal(err)
		}
		if err := confirmWFSPartitions(ctx, tx, "RI", planned); !errors.Is(err, spatial.ErrValidation) {
			t.Fatalf("unfetched fourth cell: %v", err)
		}
	})
	t.Run("bounded WFS coverage", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `INSERT INTO boundaries.states VALUES
 ('AL', ST_MakeEnvelope(-86.64,32.5,-86.639,32.501,4326)),
 ('AK', ST_MakeEnvelope(-160,55,-135,70,4326)),
 ('XX', ST_MakeEnvelope(-160,55,-120,70,4326))`); err != nil {
			t.Fatal(err)
		}
		small, err := wfsPartitions(ctx, pool, "AL")
		if err != nil || len(small) != 1 || small[0] != [4]float64{-86.64, 32.5, -86.639, 32.501} {
			t.Fatalf("unexpected edge bounds %v %v", small, err)
		}
		alaska, err := wfsPartitions(ctx, pool, "AK")
		if err != nil || len(alaska) != 1500 {
			t.Fatalf("unexpected large plan %d %v", len(alaska), err)
		}
		var failure *acquisition.Failure
		if _, err := wfsPartitions(ctx, pool, "XX"); !errors.As(err, &failure) || failure.Kind != acquisition.WFSPartitionLimit {
			t.Fatalf("unexpected overflow %v", err)
		}
	})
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
	// Simulate the interrupted first download before River takes over.
	if _, err := pool.Exec(ctx, `UPDATE atlas_etl.executions SET status='running',started_at=now(),owner_attempt=1 WHERE id=$1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	t.Run("progress follows the live operation and stops at completion", func(t *testing.T) {
		q := pipelinedb.New(pool)
		run := execution.Run{ID: ids[0], Attempt: 1}
		id, err := startStage(ctx, q, run, source{ordinal: 99}, "transform")
		if err != nil {
			t.Fatal(err)
		}
		progress := stageProgress{ctx: ctx, q: q, id: id, logger: logger}
		check := func(stage string, done, total int64) {
			t.Helper()
			rows, err := executiondb.New(pool).RecentExecutions(ctx)
			if err != nil || len(rows) != 1 {
				t.Fatalf("read progress: %v", err)
			}
			r := rows[0]
			if r.CurrentStage != stage || r.ProgressDone.Valid != (done >= 0) || (done >= 0 && r.ProgressDone.Int64 != done) ||
				r.ProgressTotal.Valid != (total >= 0) || (total >= 0 && r.ProgressTotal.Int64 != total) {
				t.Fatalf("wanted %s %d/%d, got %+v", stage, done, total, r)
			}
		}
		progress.bytes(20, -1)
		check("transform", 20, -1)
		progress.bytes(0, 200)
		check("transform", 0, 200)
		progress.bytes(200, 200)
		check("transform", 200, 200)
		progress.transforming(12345)
		check("transforming", 12345, -1)
		if err := q.FinishStage(ctx, pipelinedb.FinishStageParams{ID: id, Status: "succeeded"}); err != nil {
			t.Fatal(err)
		}
		id, err = startStage(ctx, q, run, source{ordinal: 99}, "stage")
		if err != nil {
			t.Fatal(err)
		}
		progress.id = id
		counter := progress.staging(1000)
		check("stage", 0, 100)
		progress.last = time.Time{}
		if _, err := counter.Write(make([]byte, 120)); err != nil {
			t.Fatal(err)
		}
		check("stage", 12, 100)
		progress.last = time.Time{}
		if _, err := counter.Write(make([]byte, 880)); err != nil {
			t.Fatal(err)
		}
		check("stage", 99, 100)
		progress.copying(100, 100)
		check("stage", 100, 100)
		if err := q.FinishStage(ctx, pipelinedb.FinishStageParams{ID: id, Status: "succeeded"}); err != nil {
			t.Fatal(err)
		}
		progress.bytes(2, 2)
		check("", -1, -1)
		var done int64
		if err := pool.QueryRow(ctx, "SELECT progress_done FROM atlas_etl.stage_runs WHERE id=$1", id).Scan(&done); err != nil || done != 100 {
			t.Fatalf("late progress changed finished stage %d: %v", done, err)
		}
	})
	expectFenced := func(attempt int32) {
		t.Helper()
		err := pipeline.saveCheckpoint(ctx, execution.Run{ID: ids[0], Attempt: attempt}, cachedSource, acquired{Artifact: result, etag: `"stale"`})
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("checkpoint accepted from inactive attempt %d: %v", attempt, err)
		}
	}
	expectFenced(0)
	t.Run("resource cache", func(t *testing.T) {
		verifyCache(t, pipeline, execution.Run{ID: ids[0], Attempt: 1, State: "TX"}, result)
	})
	if err := pipeline.saveCheckpoint(ctx, execution.Run{ID: ids[0], Attempt: 1}, cachedSource, acquired{Artifact: result, etag: `"installed"`}); err != nil {
		t.Fatal(err)
	}
	t.Run("share checkpoint failure is recorded after transform", func(t *testing.T) {
		// Reuse the verified GeoJSON to isolate the post-transform write.
		item := cachedSource
		item.ordinal = 2
		item.config.Adapter = registry.GoAnywhere
		item.config.Format = "GeoJSON"
		if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.artifact_checkpoints ADD CONSTRAINT reject_checkpoint CHECK(false) NOT VALID"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.artifact_checkpoints DROP CONSTRAINT reject_checkpoint"); err != nil {
				t.Error(err)
			}
		}()
		if err := pipeline.prepareSource(ctx, execution.Run{ID: ids[0], Attempt: 1}, item); err == nil {
			t.Fatal("expected checkpoint failure")
		}
		var recorded bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM atlas_etl.stage_runs WHERE execution_id=$1 AND source_ordinal=2 AND stage='transform' AND status='succeeded')
			AND EXISTS (SELECT 1 FROM atlas_etl.stage_runs WHERE execution_id=$1 AND source_ordinal=2 AND stage='record' AND status='failed' AND failure_category='record_failure')
		`, ids[0]).Scan(&recorded)
		if err != nil || !recorded {
			t.Fatalf("missing checkpoint failure history: %v", err)
		}
		rows, err := executiondb.New(pool).RecentExecutions(ctx)
		if err != nil || len(rows) != 1 || rows[0].Status != "queued" || rows[0].FailureCategory.String != "record_failure" || rows[0].ProgressDone.Valid {
			t.Fatalf("retry should retain the failed stage reason without live counters: %+v %v", rows, err)
		}
	})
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

	t.Run("missing checkpoint permits fresh acquisition", func(t *testing.T) {
		name := filepath.Join(root, "artifacts", hex.EncodeToString(result.Digest[:]))
		if err := os.Rename(name, name+".bak"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Rename(name+".bak", name); err != nil {
				t.Error(err)
			}
		}()
		_, reused, err := pipeline.extract(ctx, pipelinedb.New(pool), execution.Run{ID: ids[0]}, cachedSource, nil)
		if err == nil || reused || !strings.Contains(err.Error(), "empty provider allowlist") {
			t.Fatalf("expected attempt to open HTTP client, got %v", err)
		}
	})
	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(ctx) }()
	if _, err := blocker.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('hydro.streams'))"); err != nil {
		t.Fatal(err)
	}
	worker, err := execution.NewWorker(pool, logger, time.Minute, execution.LoadLimits{Total: 1, Heavy: 1, PerHost: 3}, pipeline.Prepare)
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
	defer func() { _ = blocker.Rollback(ctx) }()
	wait, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		recent, err := executiondb.New(pool).RecentExecutions(wait)
		if err != nil {
			t.Fatal(err)
		}
		if len(recent) == 1 && recent[0].CurrentStage == "publish" {
			break
		}
	}
	// The fixture has two features. Only the one inside the state should
	// reach staging, even when the request fell back to federal coverage.
	var staged int
	if err := pool.QueryRow(wait, "SELECT count(*) FROM atlas_etl.staged_features WHERE execution_id=$1", ids[0]).Scan(&staged); err != nil || staged != 1 {
		t.Fatalf("federal prefilter staged %d rows: %v", staged, err)
	}
	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for range ticker.C {
		var status string
		if err := pool.QueryRow(wait, "SELECT status FROM atlas_etl.executions WHERE id = $1", ids[0]).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "succeeded" {
			break
		}
	}
	expectFenced(1)
	expectFenced(2)
	recent, err := executiondb.New(pool).RecentExecutions(ctx)
	if err != nil || len(recent) != 1 || recent[0].SourceVersion != "\"installed\"" {
		t.Fatalf("missing source version %+v %v", recent, err)
	}
	var published bool
	err = pool.QueryRow(wait, `
		SELECT EXISTS (SELECT 1 FROM hydro.streams_tx WHERE name = 'fixture' AND ST_SRID(geom) = 4326)
		  AND EXISTS (SELECT 1 FROM atlas_etl.stage_runs WHERE execution_id = $1 AND stage = 'extract'
		      AND progress_done=progress_total AND progress_done>0 AND status = 'succeeded' AND output->>'reused' = 'true')
		  AND EXISTS (SELECT 1 FROM atlas_etl.publications WHERE execution_id = $1 AND row_count = 1)
	`, ids[0]).Scan(&published)
	if err != nil || !published {
		t.Fatalf("worker publication could not be verified: %v %v", published, err)
	}
}
