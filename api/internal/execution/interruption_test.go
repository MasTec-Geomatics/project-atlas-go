package execution

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

const interruptedExit = 23

// Run in a child process so neither River nor Atlas can handle the interruption.
func TestInterruptedStageWorker(t *testing.T) {
	if os.Getenv("ATLAS_TEST_STAGE_CHILD") != "1" {
		t.Skip("started by the isolated worker loss test")
	}
	dsn, err := io.ReadAll(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(t.Context(), string(dsn))
	if err != nil {
		t.Fatal("opening isolated database")
	}
	defer pool.Close()
	worker, err := NewWorker(pool, slog.Default(), time.Minute, LoadLimits{Total: 1, Heavy: 1, PerHost: 1}, func(ctx context.Context, run Run) (Publish, error) {
		if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.stage_runs(execution_id,stage,attempt,status) VALUES ($1,'stage',$2,'running')", run.ID, run.Attempt); err != nil {
			t.Error(err)
			return nil, err
		}
		if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.staged_features(execution_id,attempt,source_ordinal,clip_to_state,geometry,attributes) VALUES ($1,$2,1,false,'{}','{}')", run.ID, run.Attempt); err != nil {
			t.Error(err)
			return nil, err
		}
		os.Exit(interruptedExit)
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-worker.Stopped()
	t.Fatal("worker stopped before interruption")
}

func testStageWorkerLoss(t *testing.T, parent context.Context, store *Store, dsn string) {
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	ids, err := store.Submit(ctx, "fixture", []Request{{DatasetID: 1, State: "UT"}})
	if err != nil {
		t.Fatal(err)
	}
	id := ids[0]
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInterruptedStageWorker$", "-test.timeout=15s")
	child.Env = append(os.Environ(), "ATLAS_TEST_STAGE_CHILD=1")
	child.Stdin = strings.NewReader(dsn)
	out, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != interruptedExit {
		t.Fatalf("expected abrupt staging exit: %v %s", err, out)
	}
	pool := store.pool
	verifyTerminal(t, ctx, pool, id, "running", "running", false)
	// Advance only the dead delivery past River's rescue horizon. River must
	// detect and redeliver it without manual state changes or a new submission.
	old := executiondb.LockOwnedExecutionParams{ExecutionID: id}
	err = pool.QueryRow(ctx, `UPDATE atlas_jobs.river_job j SET attempted_at=now()-interval '2 hours'
	FROM atlas_etl.executions e WHERE e.id=$1 AND j.id=e.job_id
	RETURNING j.id,e.owner_attempt`, id).Scan(&old.JobID, &old.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := NewWorker(pool, slog.Default(), time.Minute, LoadLimits{Total: 1, Heavy: 1, PerHost: 1}, func(ctx context.Context, run Run) (Publish, error) {
		if run.ID != id || run.Attempt <= old.Attempt {
			return nil, errors.New("stale recovery claim")
		}
		job := &river.Job[LoadJob]{JobRow: &rivertype.JobRow{ID: old.JobID.Int64, Attempt: 1}, Args: LoadJob{ExecutionID: id}}
		stale := loadWorker{pool: pool}
		if err := stale.publish(ctx, job, old, func(context.Context, pgx.Tx) error {
			t.Error("stale owner entered publication")
			return errors.New("stale publication")
		}); !errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.New("stale owner not fenced")
		}
		return func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO public.publication_fixture VALUES ($1)", run.ID)
			return err
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := worker.StopAndCancel(ctx); err != nil {
			t.Error(err)
		}
	}()
	verifyTerminal(t, ctx, pool, id, "succeeded", "completed", true)
	var recovered bool
	err = pool.QueryRow(ctx, `SELECT j.attempt=2 AND e.owner_attempt=$2+1
	AND NOT EXISTS (SELECT FROM atlas_etl.staged_features WHERE execution_id=e.id)
	AND EXISTS (SELECT FROM atlas_etl.stage_runs WHERE execution_id=e.id AND attempt=$2
	AND status='failed' AND failure_category='interrupted_execution')
	FROM atlas_etl.executions e JOIN atlas_jobs.river_job j ON e.job_id=j.id
	WHERE e.id=$1 AND j.id=$3`, id, old.Attempt, old.JobID).Scan(&recovered)
	if err != nil || !recovered {
		t.Fatalf("failed to recover original job and clean abandoned staging: %v", err)
	}
}
