package execution

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

type Run struct {
	ID            int64
	DatasetID     int64
	State         string
	FederalOnly   bool
	Configuration json.RawMessage
	Attempt       int32
}

// Prepare acquires, processes and validates inputs. Publish applies only transactional
// database changes and runs while the execution row is locked.
type (
	Prepare func(context.Context, Run) (Publish, error)
	Publish func(context.Context, pgx.Tx) error
)

func NewWorker(pool *pgxpool.Pool, logger *slog.Logger, timeout time.Duration, concurrency int, prepare Prepare, register ...func(*river.Workers) error) (*river.Client[pgx.Tx], error) {
	if prepare == nil || timeout <= 0 || concurrency <= 0 {
		return nil, errors.New("worker configuration requires a pipeline, a deadline and a concurrency limit")
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &loadWorker{pool: pool, logger: logger, prepare: prepare}); err != nil {
		return nil, err
	}
	for _, extension := range register {
		if err := extension(workers); err != nil {
			return nil, err
		}
	}
	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema: migrations.JobSchema, Workers: workers, Logger: logger, JobTimeout: timeout,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: concurrency}},
	})
}

type loadWorker struct {
	river.WorkerDefaults[LoadJob]
	pool    *pgxpool.Pool
	logger  *slog.Logger
	prepare Prepare
}

func (w *loadWorker) Work(ctx context.Context, job *river.Job[LoadJob]) error {
	id := job.Args.ExecutionID
	ctx, span := otel.Tracer("atlas/reference").Start(ctx, "reference.load")
	defer span.End()
	span.SetAttributes(attribute.Int64("atlas.execution.id", id), attribute.Int64("atlas.job.id", job.ID), attribute.Int("atlas.attempt", job.Attempt))
	logger := w.logger.With("run_id", id, "job_id", job.ID, "attempt", job.Attempt,
		"trace_id", span.SpanContext().TraceID().String())
	if err := w.handle(ctx, job); err != nil {
		span.SetStatus(codes.Error, "reference execution interrupted")
		logger.WarnContext(ctx, "reference_execution_interrupted", "category", err.Error())
		return err
	}
	logger.InfoContext(ctx, "reference_execution_complete")
	return nil
}

func (w *loadWorker) handle(ctx context.Context, job *river.Job[LoadJob]) error {
	id := job.Args.ExecutionID
	jobID := pgtype.Int8{Int64: job.ID, Valid: true}
	attempt := int32(job.Attempt)
	queries := executiondb.New(w.pool)
	run, err := queries.ClaimExecution(ctx, executiondb.ClaimExecutionParams{Attempt: attempt, ExecutionID: id, JobID: jobID})
	if errors.Is(err, pgx.ErrNoRows) {
		current, err := queries.InspectExecution(ctx, id)
		if err != nil {
			return errors.New("execution_lookup_failed")
		}
		if current.JobID == jobID && current.Status == "succeeded" {
			return nil
		}
		if current.JobID == jobID && current.CancellationRequested {
			err := queries.MarkUnclaimedCanceled(ctx, executiondb.MarkUnclaimedCanceledParams{Attempt: attempt, ExecutionID: id, JobID: jobID})
			if err != nil {
				return errors.New("cancellation_recording_failed")
			}
			return river.JobCancel(errors.New("cancellation"))
		}
		return errors.New("execution_claim_rejected")
	}
	if err != nil {
		return errors.New("execution_claim_failed")
	}

	publish, err := w.prepare(ctx, Run{
		ID: id, DatasetID: run.DatasetID, State: run.State,
		FederalOnly: run.FederalOnly, Configuration: run.ConfigurationSnapshot, Attempt: attempt,
	})
	if err != nil || publish == nil {
		return w.recordFailure(ctx, job, "pipeline_preparation_failed")
	}
	if err := w.publish(ctx, job, publish); err != nil {
		return w.recordFailure(ctx, job, "publication_failed")
	}
	return nil
}

func (w *loadWorker) publish(ctx context.Context, job *river.Job[LoadJob], publish Publish) error {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := executiondb.New(tx)
	owner := ownerOf(job)
	canceled, err := q.LockOwnedExecution(ctx, owner)
	if err != nil {
		return err
	}
	if canceled {
		return context.Canceled
	}
	if err := publish(ctx, tx); err != nil {
		return err
	}
	completed, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
	if err != nil {
		return err
	}
	if completed.Attempt != job.Attempt || completed.State != rivertype.JobStateCompleted {
		return errors.New("river job attempt no longer owns publication")
	}
	if err := finish(ctx, q, owner, "succeeded", pgtype.Text{}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (w *loadWorker) recordFailure(ctx context.Context, job *river.Job[LoadJob], category string) error {
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx, err := w.pool.Begin(recovery)
	if err != nil {
		return errors.New("failure_recording_unavailable")
	}
	defer func() { _ = tx.Rollback(recovery) }()
	q := executiondb.New(tx)
	owner := ownerOf(job)
	canceled, err := q.LockOwnedExecution(recovery, owner)
	if errors.Is(err, pgx.ErrNoRows) {
		// A commit error can mean that PostgreSQL committed while the response was lost.
		current, inspectErr := q.InspectExecution(recovery, owner.ExecutionID)
		if inspectErr == nil && current.JobID == owner.JobID && current.Status == "succeeded" {
			return nil
		}
	}
	if err != nil {
		return errors.New("failure_recording_unavailable")
	}
	switch {
	case canceled:
		category = "cancellation"
		err = finish(recovery, q, owner, "canceled", pgtype.Text{})
	case job.Attempt >= job.MaxAttempts:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			category = "deadline_expiration"
		}
		err = finish(recovery, q, owner, "failed", pgtype.Text{String: category, Valid: true})
	}
	if err != nil || tx.Commit(recovery) != nil {
		return errors.New("failure_recording_unavailable")
	}
	if canceled {
		return river.JobCancel(errors.New(category))
	}
	return errors.New(category)
}

func ownerOf(job *river.Job[LoadJob]) executiondb.LockOwnedExecutionParams {
	return executiondb.LockOwnedExecutionParams{
		ExecutionID: job.Args.ExecutionID, JobID: pgtype.Int8{Int64: job.ID, Valid: true}, Attempt: int32(job.Attempt),
	}
}

func finish(ctx context.Context, q *executiondb.Queries, owner executiondb.LockOwnedExecutionParams, status string, category pgtype.Text) error {
	return q.FinishOwnedExecution(ctx, executiondb.FinishOwnedExecutionParams{
		ExecutionID: owner.ExecutionID, JobID: owner.JobID, Attempt: owner.Attempt,
		Status: status, FailureCategory: category,
	})
}
