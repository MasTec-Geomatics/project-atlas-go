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
	for {
		page, err := queries.ReconciliationCandidates(ctx, after)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, candidate := range page {
			status, category, err := s.reconcileStatus(ctx, candidate.JobID.Int64)
			if err != nil {
				return err
			}
			if status != "" {
				if err := s.reconcileExecution(ctx, candidate, status, category); err != nil {
					return err
				}
			}
			after = candidate.ID
		}
	}
}

func (s *Store) reconcileStatus(ctx context.Context, jobID int64) (string, string, error) {
	job, err := s.queue.JobGet(ctx, jobID)
	if errors.Is(err, rivertype.ErrNotFound) {
		return "reconciling", "job_record_missing", nil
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
		return "reconciling", "publication_record_missing", nil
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
	count, err := q.ReconcileExecution(ctx, executiondb.ReconcileExecutionParams{
		ID: candidate.ID, JobID: candidate.JobID, Status: status, FailureCategory: category,
	})
	if err != nil {
		return err
	}
	if count > 0 && status != "reconciling" {
		if err := q.FinishReconciledStages(ctx, executiondb.FinishReconciledStagesParams{
			ExecutionID: candidate.ID, Status: status, FailureCategory: category,
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
