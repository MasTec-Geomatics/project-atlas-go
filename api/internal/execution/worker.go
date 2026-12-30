package execution

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"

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

func NewWorker(pool *pgxpool.Pool, logger *slog.Logger, timeout time.Duration, limits LoadLimits, prepare Prepare, register ...func(*river.Workers) error) (*river.Client[pgx.Tx], error) {
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	if prepare == nil || timeout <= 0 {
		return nil, errors.New("worker configuration requires a pipeline and a deadline")
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &loadWorker{pool: pool, logger: logger, prepare: prepare, limits: limits}); err != nil {
		return nil, err
	}
	for _, extension := range register {
		if err := extension(workers); err != nil {
			return nil, err
		}
	}
	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema: migrations.JobSchema, Workers: workers, Logger: logger, JobTimeout: timeout,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: limits.Total}},
	})
}

type loadWorker struct {
	river.WorkerDefaults[LoadJob]
	pool    *pgxpool.Pool
	logger  *slog.Logger
	prepare Prepare
	limits  LoadLimits
}

func (w *loadWorker) Work(ctx context.Context, job *river.Job[LoadJob]) error {
	id := job.Args.ExecutionID
	ctx, span := otel.Tracer("atlas/reference").Start(ctx, "reference.load")
	defer span.End()
	span.SetAttributes(attribute.Int64("atlas.execution.id", id), attribute.Int64("atlas.job.id", job.ID), attribute.Int("atlas.attempt", job.Attempt))
	logger := w.logger.With("run_id", id, "job_id", job.ID, "attempt", job.Attempt,
		"trace_id", span.SpanContext().TraceID().String())
	if err := w.handle(ctx, job); err != nil {
		if errors.Is(err, errCapacity) {
			return river.JobSnooze(15 * time.Second)
		}
		if errors.Is(ctx.Err(), context.Canceled) && !errors.Is(context.Cause(ctx), rivertype.ErrJobCancelledRemotely) {
			return context.Canceled
		}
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

	run, err := w.claim(ctx, job)
	if errors.Is(err, errCapacity) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		current, err := executiondb.New(w.pool).InspectExecution(ctx, id)
		if err != nil {
			return errors.New("execution_lookup_failed")
		}
		if current.JobID == jobID && current.Status == "succeeded" {
			return nil
		}
		if current.JobID == jobID && current.CancellationRequested {
			return w.cancelUnclaimed(ctx, id, jobID)
		}
		return errors.New("execution_claim_rejected")
	}
	if err != nil {
		return errors.New("execution_claim_failed")
	}
	owner := executiondb.LockOwnedExecutionParams{ExecutionID: id, JobID: jobID, Attempt: run.OwnerAttempt}
	publish, err := w.prepare(ctx, Run{
		ID: id, DatasetID: run.DatasetID, State: run.State,
		FederalOnly: run.FederalOnly, Configuration: run.ConfigurationSnapshot, Attempt: run.OwnerAttempt,
	})
	if err != nil || publish == nil {
		return w.recordFailure(ctx, job, owner, err, "pipeline_preparation_failed")
	}
	if err := w.publish(ctx, job, owner, publish); err != nil {
		return w.recordFailure(ctx, job, owner, err, "publication_failed")
	}
	return nil
}

// River may reuse an attempt number after a graceful stop. Allocate a fresh
// fencing token for every claim, and verify this delivery still owns the job.
func (w *loadWorker) claim(ctx context.Context, job *river.Job[LoadJob]) (executiondb.ClaimExecutionRow, error) {
	var empty executiondb.ClaimExecutionRow
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := executiondb.New(tx)
	id := job.Args.ExecutionID
	jobID := pgtype.Int8{Int64: job.ID, Valid: true}
	status, err := q.LockAdmissionCandidate(ctx, executiondb.LockAdmissionCandidateParams{ExecutionID: id, JobID: jobID})
	if err != nil {
		return empty, err
	}
	current, err := river.ClientFromContext[pgx.Tx](ctx).JobGetTx(ctx, tx, job.ID)
	if err != nil {
		return empty, err
	}
	if current.State != rivertype.JobStateRunning || current.Attempt != job.Attempt || current.AttemptedAt == nil || job.AttemptedAt == nil || !current.AttemptedAt.Equal(*job.AttemptedAt) {
		return empty, errors.New("stale River delivery")
	}
	if status == "running" {
		// A recovered delivery may have unfinished stages from its old owner.
		if err := clearAttempt(ctx, q, id, "failed", pgtype.Text{String: "interrupted_execution", Valid: true}); err != nil {
			return empty, err
		}
		if err := q.QueueForRetry(ctx, id); err != nil {
			return empty, err
		}
	}
	allowed, err := w.limits.admits(ctx, tx, q, id)
	if err != nil {
		return empty, err
	}
	if !allowed {
		if err := tx.Commit(ctx); err != nil {
			return empty, err
		}
		return empty, errCapacity
	}
	run, err := q.ClaimExecution(ctx, executiondb.ClaimExecutionParams{ExecutionID: id, JobID: jobID})
	if err != nil {
		return empty, err
	}
	return run, tx.Commit(ctx)
}

func (w *loadWorker) cancelUnclaimed(ctx context.Context, id int64, jobID pgtype.Int8) error {
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		q := executiondb.New(tx)
		count, err := q.MarkUnclaimedCanceled(ctx, executiondb.MarkUnclaimedCanceledParams{ExecutionID: id, JobID: jobID})
		if err != nil || count == 0 {
			return err
		}
		return clearAttempt(ctx, q, id, "canceled", pgtype.Text{String: "cancellation", Valid: true})
	})
	if err != nil {
		return errors.New("cancellation_recording_failed")
	}
	return river.JobCancel(errors.New("cancellation"))
}

func (w *loadWorker) publish(ctx context.Context, job *river.Job[LoadJob], owner executiondb.LockOwnedExecutionParams, publish Publish) error {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := executiondb.New(tx)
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

// Request retries and provider cooldowns are handled by acquisition. Do not
// restart a whole state on a deterministic error or an exhausted rate limit.
func stopAcquisitionRetry(cause error) bool {
	var f *acquisition.Failure
	if errors.As(cause, &f) {
		return !f.Retryable || f.Kind == acquisition.RateLimited
	}
	return errors.Is(cause, spatial.ErrTransformSize) || errors.Is(cause, spatial.ErrArchiveSize) ||
		errors.Is(cause, spatial.ErrDatasetSelection) || errors.Is(cause, spatial.ErrFeatureSize)
}

func (w *loadWorker) recordFailure(ctx context.Context, job *river.Job[LoadJob], owner executiondb.LockOwnedExecutionParams, cause error, fallback string) error {
	category := FailureCategory(cause, fallback)
	terminal := stopAcquisitionRetry(cause) && ctx.Err() == nil
	var f *acquisition.Failure
	if errors.As(cause, &f) && w.logger != nil {
		w.logger.WarnContext(ctx, "reference_acquisition_failed", "run_id", owner.ExecutionID, "attempt", job.Attempt, "category", category, "http_status", f.Status, "provider_code", f.ProviderCode, "retry_after_ms", f.RetryAfter.Milliseconds(), "request_retryable", f.Retryable)
	}
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx, err := w.pool.Begin(recovery)
	if err != nil {
		return errors.New("failure_recording_unavailable")
	}
	defer func() { _ = tx.Rollback(recovery) }()
	q := executiondb.New(tx)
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
	stageState := "failed"
	switch {
	case canceled:
		stageState = "canceled"
		category = "cancellation"
		err = finish(recovery, q, owner, "canceled", pgtype.Text{})
	case errors.Is(ctx.Err(), context.Canceled):
		category = "worker_interrupted"
		err = q.QueueForRetry(recovery, owner.ExecutionID)
	case terminal || job.Attempt >= job.MaxAttempts:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			category = "deadline_expiration"
		}
		err = finish(recovery, q, owner, "failed", pgtype.Text{String: category, Valid: true})
	default:
		err = q.QueueForRetry(recovery, owner.ExecutionID)
	}
	if err == nil {
		err = clearAttempt(recovery, q, owner.ExecutionID, stageState, pgtype.Text{String: category, Valid: true})
	}
	if err != nil || tx.Commit(recovery) != nil {
		return errors.New("failure_recording_unavailable")
	}
	if canceled || terminal {
		return river.JobCancel(errors.New(category))
	}
	return errors.New(category)
}

// Call only while owning the execution row lock. A new owner cannot start
// staging until the cleanup commits, and stale writers check ownership at commit.
func clearAttempt(ctx context.Context, q *executiondb.Queries, id int64, status string, category pgtype.Text) error {
	if err := q.FinishOpenStages(ctx, executiondb.FinishOpenStagesParams{ExecutionID: id, Status: status, FailureCategory: category}); err != nil {
		return err
	}
	return q.ClearStagedFeatures(ctx, id)
}

func finish(ctx context.Context, q *executiondb.Queries, owner executiondb.LockOwnedExecutionParams, status string, category pgtype.Text) error {
	return q.FinishOwnedExecution(ctx, executiondb.FinishOwnedExecutionParams{
		ExecutionID: owner.ExecutionID, JobID: owner.JobID, Attempt: owner.Attempt,
		Status: status, FailureCategory: category,
	})
}
