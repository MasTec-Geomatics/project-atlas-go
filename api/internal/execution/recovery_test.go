package execution

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// The worker receives the same failure signal after a lost COMMIT response
// as after a rollback. Exercise that path against a real committed River job.
func testLostCommit(t *testing.T, ctx context.Context, store *Store, id int64) {
	owner := executiondb.LockOwnedExecutionParams{ExecutionID: id}
	if err := store.pool.QueryRow(ctx, "SELECT job_id,owner_attempt FROM atlas_etl.executions WHERE id=$1", id).Scan(&owner.JobID, &owner.Attempt); err != nil {
		t.Fatal(err)
	}
	job := &river.Job[LoadJob]{JobRow: &rivertype.JobRow{ID: owner.JobID.Int64, Attempt: 1, MaxAttempts: 1}, Args: LoadJob{ExecutionID: id}}
	w := loadWorker{pool: store.pool}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := w.recordFailure(canceled, job, owner, nil, "publication_failed"); err != nil {
		t.Fatalf("lost acknowledgement overwrote committed success: %v", err)
	}
	if err := w.publish(ctx, job, owner, func(context.Context, pgx.Tx) error { t.Error("published twice"); return nil }); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("late publisher not fenced: %v", err)
	}
	verifyTerminal(t, ctx, store.pool, id, "succeeded", "completed", true)
}

func testRecovery(t *testing.T, parent context.Context, store *Store) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	pool := store.pool
	if _, err := pool.Exec(ctx, `
 CREATE TABLE public.wait_fixture (id bigint);
 ALTER TABLE atlas_etl.executions ADD CONSTRAINT reject_status CHECK (state <> 'ND' OR status <> 'failed');
 `); err != nil {
		t.Fatal(err)
	}
	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(ctx) }()
	if _, err := blocker.Exec(ctx, "SELECT pg_advisory_xact_lock(9191); LOCK public.wait_fixture IN ACCESS SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	ids, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "MI"}, {DatasetID: 1, State: "MO"}, {DatasetID: 1, State: "ND"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE atlas_jobs.river_job SET max_attempts=1 WHERE id IN (SELECT job_id FROM atlas_etl.executions WHERE id=ANY($1))", ids); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan string, 2)
	w, err := NewWorker(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 2*time.Second, LoadLimits{Total: 3, Heavy: 3, PerHost: 3}, func(ctx context.Context, run Run) (Publish, error) {
		if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.stage_runs (execution_id,stage,attempt,status) VALUES ($1,'stage',$2,'running')", run.ID, run.Attempt); err != nil {
			return nil, err
		}
		if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.staged_features(execution_id,attempt,source_ordinal,clip_to_state,geometry,attributes) VALUES ($1,$2,1,false,'{}','{}')", run.ID, run.Attempt); err != nil {
			return nil, err
		}
		if run.State == "ND" {
			return nil, errors.New("simulate failed status recording")
		}
		return func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO public.publication_fixture VALUES($1)", run.ID); err != nil {
				return err
			}
			waiting <- run.State
			query := "SELECT pg_advisory_xact_lock(9191)"
			if run.State == "MO" {
				query = "ALTER TABLE public.wait_fixture ADD COLUMN late integer"
			}
			_, err := tx.Exec(ctx, query)
			return err
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.StopAndCancel(ctx); err != nil {
			t.Error(err)
		}
	}()
	for range 2 {
		select {
		case <-waiting:
		case <-ctx.Done():
			t.Fatal("publication did not reach both lock waits")
		}
	}
	for _, id := range ids[:2] {
		verifyTerminal(t, ctx, pool, id, "failed", "discarded", false)
		var reason string
		if err := pool.QueryRow(ctx, "SELECT failure_category FROM atlas_etl.executions WHERE id=$1", id).Scan(&reason); err != nil || reason != "deadline_expiration" {
			t.Fatalf("deadline category %s %v", reason, err)
		}
	}
	verifyTerminal(t, ctx, pool, ids[2], "running", "discarded", false)
	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "ALTER TABLE atlas_etl.executions DROP CONSTRAINT reject_status"); err != nil {
		t.Fatal(err)
	}
	if err := store.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		verifyTerminal(t, ctx, pool, id, "failed", "discarded", false)
		var clean bool
		if err := pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM atlas_etl.staged_features WHERE execution_id=$1)
 AND EXISTS (SELECT FROM atlas_etl.stage_runs WHERE execution_id=$1 AND status='failed')
 AND NOT EXISTS (SELECT FROM information_schema.columns WHERE table_name='wait_fixture' AND column_name='late')`, id).Scan(&clean); err != nil || !clean {
			t.Fatalf("abandoned staging or late DDL for %d: %v", id, err)
		}
	}
}
