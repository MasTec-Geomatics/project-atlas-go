package execution

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

var (
	ErrNoSources        = errors.New("no enabled sources")
	ErrStalePublication = errors.New("installed publication changed")
	ErrPublicationBusy  = errors.New("publication scope already has an active execution")
	ErrConflictingMode  = errors.New("publication scope requested in both source modes")
	ErrNotCancelable    = errors.New("execution is no longer cancelable")
)

type Request struct {
	ExpectedPublicationID int64
	DatasetID             int64
	State                 string
	FederalOnly           bool
}

type LoadJob struct {
	ExecutionID int64 `json:"execution_id"`
}

func (LoadJob) Kind() string { return "reference_load_v1" }

type Store struct {
	pool  *pgxpool.Pool
	queue *river.Client[pgx.Tx]
}

func New(pool *pgxpool.Pool) (*Store, error) {
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: migrations.JobSchema})
	if err != nil {
		return nil, fmt.Errorf("initialize reference job producer: %w", err)
	}
	return &Store{pool: pool, queue: queue}, nil
}

type publicationScope struct {
	dataset int64
	state   string
}

type RevisionSnapshot struct {
	RevisionID    int64           `json:"revision_id"`
	SourceID      int64           `json:"source_id"`
	ProviderID    int64           `json:"provider_id"`
	Configuration json.RawMessage `json:"configuration"`
	RequestPolicy json.RawMessage `json:"request_policy"`
	Fingerprint   []byte          `json:"retrieval_fingerprint"`
}

type BatchError struct {
	Request Request
	Err     error
}

func (e *BatchError) Error() string {
	return fmt.Sprintf("submit dataset %d in %s: %v", e.Request.DatasetID, e.Request.State, e.Err)
}
func (e *BatchError) Unwrap() error { return e.Err }

func (s *Store) Submit(ctx context.Context, actor string, requests []Request) ([]int64, error) {
	return s.SubmitValidated(ctx, actor, requests, nil)
}

func (s *Store) SubmitValidated(ctx context.Context, actor string, requests []Request, validate func(RevisionSnapshot) error) ([]int64, error) {
	if strings.TrimSpace(actor) == "" || len(requests) == 0 {
		return nil, errors.New("an actor and at least one publication scope are required")
	}
	batch := make([]Request, 0, len(requests))
	isolation := pgx.RepeatableRead
	byScope := make(map[publicationScope]Request, len(requests))
	for _, request := range requests {
		scope := publicationScope{request.DatasetID, request.State}
		if prior, exists := byScope[scope]; exists {
			if prior.FederalOnly != request.FederalOnly {
				return nil, fmt.Errorf("%s for dataset %d: %w", request.State, request.DatasetID, ErrConflictingMode)
			}
			if prior.ExpectedPublicationID != request.ExpectedPublicationID {
				return nil, ErrStalePublication
			}
			continue
		}
		// Conditional refreshes need a fresh snapshot after acquiring the
		// unique active-slice slot. Manual batches retain repeatable reads.
		if request.ExpectedPublicationID != 0 {
			isolation = pgx.ReadCommitted
		}
		byScope[scope] = request
		batch = append(batch, request)
	}
	order := make([]int, len(batch))
	for i := range order {
		order[i] = i
	}
	// Use one insertion order to avoid circular waits between overlapping batches.
	slices.SortFunc(order, func(i, j int) int {
		a, b := batch[i], batch[j]
		return cmp.Or(cmp.Compare(a.DatasetID, b.DatasetID), cmp.Compare(a.State, b.State))
	})

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: isolation})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := executiondb.New(tx)
	ids := make([]int64, len(batch))
	for _, i := range order {
		request := batch[i]
		id, err := s.insert(ctx, tx, queries, actor, request, validate)
		if err != nil {
			return nil, &BatchError{Request: request, Err: err}
		}
		ids[i] = id
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit reference batch: %w", err)
	}
	return ids, nil
}

func (s *Store) insert(ctx context.Context, tx pgx.Tx, q *executiondb.Queries, actor string, request Request, validate func(RevisionSnapshot) error) (int64, error) {
	revisions, err := q.SelectRevisions(ctx, executiondb.SelectRevisionsParams{
		DatasetID: request.DatasetID, State: request.State, FederalOnly: request.FederalOnly,
	})
	if err != nil {
		return 0, err
	}
	if len(revisions) == 0 {
		return 0, ErrNoSources
	}
	snapshots := make([]RevisionSnapshot, 0, len(revisions))
	for _, revision := range revisions {
		snapshot := RevisionSnapshot{
			RevisionID: revision.ID, SourceID: revision.SourceID, ProviderID: revision.ProviderID,
			Configuration: revision.Configuration, RequestPolicy: revision.RequestPolicy,
			Fingerprint: revision.RetrievalFingerprint,
		}
		if validate != nil {
			if err := validate(snapshot); err != nil {
				return 0, err
			}
		}
		snapshots = append(snapshots, snapshot)
	}
	configuration, err := json.Marshal(struct {
		Sources []RevisionSnapshot `json:"sources"`
	}{snapshots})
	if err != nil {
		return 0, err
	}

	id, err := q.InsertExecution(ctx, executiondb.InsertExecutionParams{
		DatasetID: request.DatasetID, State: request.State, FederalOnly: request.FederalOnly,
		RequestedBy: actor, ConfigurationSnapshot: configuration,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "one_active_publication_per_slice" {
			return 0, ErrPublicationBusy
		}
		return 0, err
	}
	if request.ExpectedPublicationID != 0 {
		installed, err := q.InstalledPublication(ctx, executiondb.InstalledPublicationParams{DatasetID: request.DatasetID, State: request.State})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		if err != nil || installed.ExecutionID != request.ExpectedPublicationID || installed.FederalOnly != request.FederalOnly {
			return 0, ErrStalePublication
		}
	}
	for i, revision := range revisions {
		if err := q.InsertExecutionSource(ctx, executiondb.InsertExecutionSourceParams{
			ExecutionID: id, SourceRevisionID: revision.ID, Ordinal: int32(i + 1),
		}); err != nil {
			return 0, err
		}
	}
	job, err := s.queue.InsertTx(ctx, tx, LoadJob{ExecutionID: id}, &river.InsertOpts{MaxAttempts: 4})
	if err != nil {
		return 0, err
	}
	return id, q.AttachJob(ctx, executiondb.AttachJobParams{
		ID: id, JobID: pgtype.Int8{Int64: job.Job.ID, Valid: true},
	})
}

func (s *Store) Cancel(ctx context.Context, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := executiondb.New(tx)
	execution, err := queries.LockExecution(ctx, id)
	if err != nil {
		return err
	}
	switch execution.Status {
	case "canceled":
		return nil
	case "queued", "running":
	default:
		return ErrNotCancelable
	}
	if !execution.JobID.Valid {
		return errors.New("execution has no associated job")
	}
	job, err := s.queue.JobCancelTx(ctx, tx, execution.JobID.Int64)
	if err != nil {
		return err
	}
	if execution.Status == "queued" && job.State == rivertype.JobStateCancelled {
		err = queries.MarkCanceled(ctx, id)
		if err == nil {
			err = clearAttempt(ctx, queries, id, "canceled", pgtype.Text{String: "cancellation", Valid: true})
		}
	} else {
		err = queries.RequestCancellation(ctx, id)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) observeCounts(ctx context.Context) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := executiondb.New(s.pool).LoadCounts(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.Status] = row.Total
	}
	return counts, nil
}
