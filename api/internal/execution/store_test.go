package execution

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestTransactionalSubmissionAndCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6",
		postgres.WithDatabase("reference"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := container.Terminate(cleanup); err != nil {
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
		INSERT INTO atlas_etl.datasets (publication_schema, publication_table) VALUES ('boundaries','counties');
		INSERT INTO atlas_etl.providers (slug, name) VALUES ('census','Census');
		INSERT INTO atlas_etl.sources (dataset_id, provider_id) VALUES (1,1),(1,1),(1,1);
		INSERT INTO atlas_etl.source_revisions
		    (source_id,revision_number,revision_author,configuration,retrieval_fingerprint,state,enabled)
		VALUES
		    (1,1,'fixture','{"name":"national"}',decode(repeat('aa',32),'hex'),NULL,true),
		    (2,1,'fixture','{"name":"texas"}',decode(repeat('bb',32),'hex'),'TX',true),
		    (3,1,'fixture','{"name":"disabled"}',decode(repeat('cc',32),'hex'),'TX',false);
		UPDATE atlas_etl.sources SET active_revision_id = id;
	`); err != nil {
		t.Fatal(err)
	}

	store, err := New(pool)
	if err != nil {
		t.Fatal(err)
	}
	tx := Request{DatasetID: 1, State: "TX"}
	noSources := Request{DatasetID: 2, State: "TX"}
	if _, err := store.Submit(ctx, "fixture", []Request{tx, noSources}); !errors.Is(err, ErrNoSources) {
		t.Fatalf("expected no-source error, got %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM atlas_jobs.river_job").Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial batch left jobs: %d %v", count, err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM atlas_etl.executions").Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial batch left executions: %d %v", count, err)
	}

	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	success := make(chan int64, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids, err := store.Submit(ctx, "fixture", []Request{tx, tx})
			if err == nil {
				if len(ids) != 1 {
					t.Errorf("deduplication returned %v", ids)
				} else {
					success <- ids[0]
				}
			}
			outcomes <- err
		}()
	}
	wg.Wait()
	close(outcomes)
	close(success)
	for err := range outcomes {
		if err != nil && !errors.Is(err, ErrPublicationBusy) {
			t.Fatalf("unexpected submission error: %v", err)
		}
	}
	if len(success) != 1 {
		t.Fatalf("expected one active publication, got %d", len(success))
	}
	id := <-success
	checkLoadMetrics(t, store, 1, 0, 0)
	var sourceID int64
	if err := pool.QueryRow(ctx, "SELECT source_revision_id FROM atlas_etl.execution_sources WHERE execution_id=$1", id).Scan(&sourceID); err != nil || sourceID != 2 {
		t.Fatalf("selected revision = %d, err = %v", sourceID, err)
	}
	if err := store.Cancel(ctx, id); err != nil {
		t.Fatal(err)
	}
	var status, jobStatus string
	if err := pool.QueryRow(ctx, `
		SELECT e.status, j.state FROM atlas_etl.executions e
		JOIN atlas_jobs.river_job j ON j.id = e.job_id WHERE e.id = $1
	`, id).Scan(&status, &jobStatus); err != nil || status != "canceled" || jobStatus != "cancelled" {
		t.Fatalf("cancellation did not transition both records: %q %q %v", status, jobStatus, err)
	}

	checkLoadMetrics(t, store, 0, 0, 1)
	t.Run("missing queue job frees its scope and cleans interrupted stage", func(t *testing.T) {
		ids, err := store.Submit(ctx, "fixture", []Request{tx})
		if err != nil {
			t.Fatal(err)
		}
		active := ids[0]
		if _, err := pool.Exec(ctx, "UPDATE atlas_etl.executions SET created_at=now()-interval '1 day' WHERE id=$1", active); err != nil {
			t.Fatal(err)
		}
		recent, err := executiondb.New(pool).RecentExecutions(ctx)
		if err != nil || len(recent) != 1 || recent[0].ID != active {
			t.Errorf("active load hidden: %+v %v", recent, err)
		}
		for _, sql := range []string{
			"DELETE FROM atlas_jobs.river_job WHERE id=(SELECT job_id FROM atlas_etl.executions WHERE id=$1)",
			"INSERT INTO atlas_etl.stage_runs(execution_id,stage,attempt,status) VALUES ($1,'stage',1,'running')",
			"INSERT INTO atlas_etl.staged_features(execution_id,attempt,source_ordinal,clip_to_state,geometry,attributes) VALUES ($1,1,1,false,'{}','{}')",
		} {
			if _, err := pool.Exec(ctx, sql, active); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		var done bool
		if err := pool.QueryRow(ctx, "SELECT status='failed' AND NOT EXISTS(SELECT 1 FROM atlas_etl.staged_features WHERE execution_id=$1) AND NOT EXISTS(SELECT 1 FROM atlas_etl.stage_runs WHERE execution_id=$1 AND status='running') FROM atlas_etl.executions WHERE id=$1", active).Scan(&done); err != nil || !done {
			t.Fatalf("missing job not recovered: %v", err)
		}
	})
	t.Run("one failed repair does not starve later jobs", func(t *testing.T) {
		ids, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "CA"}, {DatasetID: 1, State: "OR"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if _, err := pool.Exec(ctx, "DELETE FROM atlas_jobs.river_job WHERE id=(SELECT job_id FROM atlas_etl.executions WHERE id=$1)", id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.executions ADD CONSTRAINT fail_ca_repair CHECK(state<>'CA' OR status<>'failed') NOT VALID"); err != nil {
			t.Fatal(err)
		}
		if err := store.Reconcile(ctx); err == nil {
			t.Error("missing candidate failure")
		}
		var done bool
		if err := pool.QueryRow(ctx, "SELECT status='failed' FROM atlas_etl.executions WHERE state='OR'").Scan(&done); err != nil || !done {
			t.Errorf("later candidate skipped: %v", err)
		}
		if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.executions DROP CONSTRAINT fail_ca_repair"); err != nil {
			t.Fatal(err)
		}
		if err := store.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("shutdown does not exhaust a final attempt", func(t *testing.T) {
		ids, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "HI"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "UPDATE atlas_jobs.river_job SET max_attempts=1 WHERE id=(SELECT job_id FROM atlas_etl.executions WHERE id=$1)", ids[0]); err != nil {
			t.Fatal(err)
		}
		wait, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		first := make(chan int32, 1)
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		worker, err := NewWorker(pool, logger, time.Minute, LoadLimits{Total: 1, Heavy: 1, PerHost: 3}, func(ctx context.Context, run Run) (Publish, error) {
			first <- run.Attempt
			<-ctx.Done()
			return nil, ctx.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.Start(ctx); err != nil {
			t.Fatal(err)
		}
		var previous int32
		select {
		case previous = <-first:
		case <-wait.Done():
			t.Fatal(wait.Err())
		}
		if err := worker.StopAndCancel(wait); err != nil {
			t.Fatal(err)
		}
		resume, err := NewWorker(pool, logger, time.Minute, LoadLimits{Total: 1, Heavy: 1, PerHost: 3}, func(ctx context.Context, run Run) (Publish, error) {
			if run.Attempt <= previous {
				t.Error("stale owner token reused")
			}
			return func(context.Context, pgx.Tx) error { return nil }, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := resume.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := resume.Stop(ctx); err != nil {
				t.Error(err)
			}
		}()
		for {
			var state string
			if err := pool.QueryRow(wait, "SELECT status FROM atlas_etl.executions WHERE id=$1", ids[0]).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if state == "failed" {
				t.Fatal("shutdown consumed final attempt")
			}
			if state == "succeeded" {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	})

	t.Run("heavy and host limits let eligible light loads pass", func(t *testing.T) {
		testLoadScheduling(t, ctx, store)
	})

	t.Run("same-state boundary prerequisites", func(t *testing.T) {
		fixture, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = fixture.Rollback(ctx) }()
		datasetID := func(name string) int64 {
			t.Helper()
			var id int64
			if err := fixture.QueryRow(ctx, "INSERT INTO atlas_etl.datasets(publication_schema,publication_table) VALUES ('boundaries',$1) RETURNING id", name).Scan(&id); err != nil {
				t.Fatal(err)
			}
			return id
		}
		states, countyFiles, other := datasetID("states"), datasetID("county_files"), datasetID("other")
		insert := func(dataset int64, state, configuration string) int64 {
			t.Helper()
			var id int64
			if err := fixture.QueryRow(ctx, "INSERT INTO atlas_etl.executions (dataset_id,state,requested_by,configuration_snapshot) VALUES ($1,$2,'fixture',$3) RETURNING id", dataset, state, configuration).Scan(&id); err != nil {
				t.Fatal(err)
			}
			return id
		}
		q := executiondb.New(fixture)
		check := func(id int64, want bool) {
			t.Helper()
			if got, err := q.PendingBoundary(ctx, id); err != nil || got != want {
				t.Fatalf("execution %d waiting=%t, want %t: %v", id, got, want, err)
			}
		}
		counties := insert(1, "AK", "{}")
		outline := insert(states, "AK", "{}")
		countyPlan := insert(countyFiles, "AK", `{"sources":[{"configuration":{"archive_member":"{county}.zip"}}]}`)
		ordinary := insert(other, "AK", "{}")
		check(outline, false)
		check(counties, true)
		check(ordinary, true)
		check(insert(other, "AL", "{}"), false)
		if _, err := fixture.Exec(ctx, "UPDATE atlas_etl.executions SET status='succeeded',finished_at=now() WHERE id=$1", outline); err != nil {
			t.Fatal(err)
		}
		check(counties, false)
		check(ordinary, false)
		check(countyPlan, true)
		if _, err := fixture.Exec(ctx, "UPDATE atlas_etl.executions SET status='canceled',finished_at=now() WHERE id=$1", counties); err != nil {
			t.Fatal(err)
		}
		check(countyPlan, false)
	})

	if _, err := pool.Exec(ctx, "CREATE TABLE public.publication_fixture (execution_id bigint PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	t.Run("deadline and failed status recovery", func(t *testing.T) { testRecovery(t, ctx, store) })
	t.Run("worker loss during staging", func(t *testing.T) { testStageWorkerLoss(t, ctx, store, dsn) })
	federal := tx
	federal.FederalOnly = true
	if _, err := store.Submit(ctx, "fixture", []Request{tx, federal}); !errors.Is(err, ErrConflictingMode) {
		t.Fatalf("expected conflicting source modes, got %v", err)
	}
	tx.FederalOnly = true
	ids, err := store.Submit(ctx, "fixture", []Request{tx})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT source_revision_id FROM atlas_etl.execution_sources WHERE execution_id=$1", ids[0]).Scan(&sourceID); err != nil || sourceID != 1 {
		t.Fatalf("federal revision = %d, err = %v", sourceID, err)
	}

	orphaned, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "WA"}})
	if err != nil {
		t.Fatal(err)
	}
	var orphanedJob int64
	if err := pool.QueryRow(ctx, "SELECT job_id FROM atlas_etl.executions WHERE id=$1", orphaned[0]).Scan(&orphanedJob); err != nil {
		t.Fatal(err)
	}
	// Simulate an interruption before Atlas can acknowledge River cancellation.
	if _, err := store.queue.JobCancel(ctx, orphanedJob); err != nil {
		t.Fatal(err)
	}
	if err := store.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT status FROM atlas_etl.executions WHERE id=$1", orphaned[0]).Scan(&status); err != nil || status != "canceled" {
		t.Fatalf("reconciliation left the occupied scope %s: %v", status, err)
	}

	failed, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "FL"}})
	if err != nil {
		t.Fatal(err)
	}
	// Exercise a terminal publication error without waiting for asynchronous retries.
	if _, err := pool.Exec(ctx, `
		UPDATE atlas_jobs.river_job SET max_attempts = 1
		WHERE id = (SELECT job_id FROM atlas_etl.executions WHERE id = $1)
	`, failed[0]); err != nil {
		t.Fatal(err)
	}
	running, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "AZ"}})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	worker, err := NewWorker(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Minute, LoadLimits{Total: 1, Heavy: 1, PerHost: 3},
		func(ctx context.Context, run Run) (Publish, error) {
			if run.ID == running[0] {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if run.ID == failed[0] {
				if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.stage_runs(execution_id,stage,attempt,status) VALUES ($1,'publish',$2,'running')", run.ID, run.Attempt); err != nil {
					return nil, err
				}
			}
			return func(ctx context.Context, tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, "INSERT INTO public.publication_fixture VALUES ($1)", run.ID); err != nil {
					return err
				}
				if run.ID == failed[0] {
					return errors.New("validation fixture: prevent commit")
				}
				return nil
			}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(stop); err != nil {
			t.Error(err)
		}
	}()
	wait, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	select {
	case <-started:
	case <-wait.Done():
		t.Fatal("worker did not claim the cancellation fixture")
	}
	if err := store.Cancel(wait, running[0]); err != nil {
		t.Fatal(err)
	}
	verifyTerminal(t, wait, pool, ids[0], "succeeded", "completed", true)
	t.Run("lost commit acknowledgement", func(t *testing.T) {
		testLostCommit(t, ctx, store, ids[0])
	})
	verifyTerminal(t, wait, pool, failed[0], "failed", "discarded", false)
	verifyTerminal(t, wait, pool, running[0], "canceled", "cancelled", false)
	var stage string
	if err := pool.QueryRow(wait, "SELECT status FROM atlas_etl.stage_runs WHERE execution_id=$1 AND stage='publish'", failed[0]).Scan(&stage); err != nil || stage != "failed" {
		t.Fatalf("failed stage lost after rollback: %s, %v", stage, err)
	}
}

func verifyTerminal(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id int64, executionState, riverState string, published bool) {
	t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status, jobStatus string
		var hasPublication bool
		err := pool.QueryRow(ctx, `
			SELECT e.status, j.state, p.execution_id IS NOT NULL
			FROM atlas_etl.executions e
			JOIN atlas_jobs.river_job j ON j.id=e.job_id
			LEFT JOIN public.publication_fixture p ON p.execution_id=e.id WHERE e.id=$1
		`, id).Scan(&status, &jobStatus, &hasPublication)
		if err != nil {
			t.Fatal(err)
		}
		if status == executionState && jobStatus == riverState && hasPublication == published {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("execution %d has status %s, River status %s and published=%t", id, status, jobStatus, hasPublication)
		case <-ticker.C:
		}
	}
}

// Exercise River delivery and cancellation against the same isolated PostGIS
// fixture. Existing jobs keep pinned endpoints even when Heavy changes later.
func testLoadScheduling(t *testing.T, parent context.Context, store *Store) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	pool := store.pool
	if _, err := pool.Exec(ctx, `
        INSERT INTO atlas_etl.datasets (publication_schema,publication_table)
        VALUES ('hydro','big'),('hydro','other'),('hydro','small'),('hydro','local');
        INSERT INTO atlas_etl.sources (dataset_id, provider_id) VALUES (2,1),(3,1),(4,1),(5,1);
        INSERT INTO atlas_etl.source_revisions
            (source_id,revision_number,revision_author,configuration,retrieval_fingerprint,state,enabled)
        VALUES
            (4,1,'fixture','{"endpoint":"https://a.test/files","heavy":true}',decode(repeat('01',32),'hex'),NULL,true),
            (5,1,'fixture','{"endpoint":"https://b.test/"}',decode(repeat('02',32),'hex'),NULL,true),
            (6,1,'fixture','{"endpoint":"https://a.test/maps"}',decode(repeat('03',32),'hex'),NULL,true),
            (7,1,'fixture','{"endpoint":"https://c.test/"}',decode(repeat('04',32),'hex'),NULL,true);
        UPDATE atlas_etl.sources SET active_revision_id=id WHERE id BETWEEN 4 AND 7;
    `); err != nil {
		t.Fatal(err)
	}
	ids, err := store.Submit(ctx, "fixture", []Request{
		{DatasetID: 2, State: "TX"}, {DatasetID: 3, State: "TX"}, {DatasetID: 4, State: "TX"}, {DatasetID: 5, State: "TX"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A newly marked heavy plan must wait for a job pinned as heavy, even
	// though the first plan's current definition is now light. Simulate an
	// older worker leaving its execution running between attempts.
	if _, err := pool.Exec(ctx, `
        INSERT INTO atlas_etl.source_revisions
            (source_id,revision_number,revision_author,configuration,retrieval_fingerprint,state,enabled)
        VALUES
            (4,2,'fixture','{"endpoint":"https://d.test/"}',decode(repeat('05',32),'hex'),NULL,true),
            (5,2,'fixture','{"endpoint":"https://b.test/","heavy":true}',decode(repeat('06',32),'hex'),NULL,true);
        UPDATE atlas_etl.sources SET active_revision_id=id+4 WHERE id IN (4,5);
        UPDATE atlas_etl.executions SET status='running' WHERE dataset_id=3;
        UPDATE atlas_jobs.river_job SET state='scheduled',scheduled_at=now()+interval '1 day'
        WHERE id IN (SELECT job_id FROM atlas_etl.executions WHERE dataset_id BETWEEN 3 AND 5);
    `); err != nil {
		t.Fatal(err)
	}

	started := make(chan int64, 4)
	release := make(chan struct{})
	prepare := func(ctx context.Context, run Run) (Publish, error) {
		select {
		case started <- run.ID:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-release:
			return func(context.Context, pgx.Tx) error { return nil }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker, err := NewWorker(pool, logger, time.Minute, LoadLimits{Total: 2, Heavy: 1, PerHost: 1}, prepare)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(release)
		if err := worker.Stop(parent); err != nil {
			t.Error(err)
		}
	}()
	await := func(want int64) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("started %d, want %d", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	await(ids[0])
	if _, err := pool.Exec(ctx, `
        UPDATE atlas_jobs.river_job SET state='available',scheduled_at=now()
        WHERE id IN (SELECT job_id FROM atlas_etl.executions WHERE dataset_id BETWEEN 3 AND 5)
    `); err != nil {
		t.Fatal(err)
	}
	await(ids[3])
	for _, id := range ids[1:3] {
		for {
			var waiting bool
			if err := pool.QueryRow(ctx, `
                SELECT e.status='queued' AND e.owner_attempt=0 AND j.attempt=0 AND j.metadata ? 'snoozes'
                FROM atlas_etl.executions e JOIN atlas_jobs.river_job j ON j.id=e.job_id WHERE e.id=$1
            `, id).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err := store.Cancel(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
}
