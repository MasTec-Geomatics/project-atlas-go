package execution

import (
	"context"
	"errors"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river/rivertype"
)

// Reconcile repairs execution history if a worker exited before recording the
// final River state. Publication success remains authoritative in PostgreSQL.
func (s *Store) Reconcile(ctx context.Context) error {
	queries := executiondb.New(s.pool)
	var after int64
	var failures []error
	for {
		page, err := queries.ReconciliationCandidates(ctx, after)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		if len(page) == 0 {
			return errors.Join(failures...)
		}
		for _, candidate := range page {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			after = candidate.ID
			status, category, err := s.reconcileStatus(ctx, candidate.JobID.Int64)
			if err == nil && status != "" {
				err = s.reconcileExecution(ctx, candidate, status, category)
			}
			if err != nil {
				failures = append(failures, err)
			}
		}
	}
}

func (s *Store) reconcileStatus(ctx context.Context, jobID int64) (string, string, error) {
	job, err := s.queue.JobGet(ctx, jobID)
	if errors.Is(err, rivertype.ErrNotFound) {
		return "failed", "job_record_missing", nil
	}
	if err != nil {
		return "", "", err
	}
	switch job.State {
	case rivertype.JobStateCancelled:
		return "canceled", "cancellation", nil
	case rivertype.JobStateDiscarded:
		return "failed", "worker_attempts_exhausted", nil
	case rivertype.JobStateCompleted:
		return "failed", "publication_record_missing", nil
	default:
		return "", "", nil
	}
}

func (s *Store) reconcileExecution(ctx context.Context, candidate executiondb.ReconciliationCandidatesRow, status, name string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := executiondb.New(tx)
	category := pgtype.Text{String: name, Valid: true}
	// Publication, job completion and the terminal execution update use the
	// same transaction. Lock first so a late publisher either wins or is fenced.
	row, err := q.LockExecution(ctx, candidate.ID)
	if err != nil {
		return err
	}
	if candidate.JobID != row.JobID {
		return nil
	}
	published, err := q.HasPublication(ctx, candidate.ID)
	if err != nil {
		return err
	}
	if published {
		status = "succeeded"
		category = pgtype.Text{}
	}
	count, err := q.ReconcileExecution(ctx, executiondb.ReconcileExecutionParams{
		ID: candidate.ID, JobID: candidate.JobID, Status: status, FailureCategory: category,
	})
	if err != nil {
		return err
	}
	if count > 0 {
		if err := clearAttempt(ctx, q, candidate.ID, status, category); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
