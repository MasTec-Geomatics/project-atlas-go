package monitor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor/monitordb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

type checkJob struct {
	BatchID int64 `json:"batch_id"`
}

func (checkJob) Kind() string { return "reference_source_check_v1" }

type Checks struct {
	pool  *pgxpool.Pool
	queue *river.Client[pgx.Tx]
	q     *monitordb.Queries
}

func New(pool *pgxpool.Pool) (*Checks, error) {
	queue, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: migrations.JobSchema})
	if err != nil {
		return nil, err
	}
	return &Checks{pool: pool, queue: queue, q: monitordb.New(pool)}, nil
}

func (c *Checks) Submit(ctx context.Context, actor string) (int64, error) {
	active, err := c.q.ActiveBatch(ctx)
	if err == nil {
		batch, err := c.Status(ctx, active)
		if err != nil {
			return 0, err
		}
		if batch.Status == "queued" || batch.Status == "running" {
			return active, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := c.submitTx(ctx, tx, actor)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

func (c *Checks) submitTx(ctx context.Context, tx pgx.Tx, actor string) (int64, error) {
	q := monitordb.New(tx)
	id, err := q.StartBatch(ctx, actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return q.ActiveBatch(ctx)
	}
	if err != nil {
		return 0, err
	}
	if err := q.PinCheckTargets(ctx, id); err != nil {
		return 0, err
	}
	job, err := c.queue.InsertTx(ctx, tx, checkJob{BatchID: id}, &river.InsertOpts{MaxAttempts: 4})
	if err != nil {
		return 0, err
	}
	if err := q.AttachBatchJob(ctx, monitordb.AttachBatchJobParams{BatchID: id, JobID: pgtype.Int8{Int64: job.Job.ID, Valid: true}}); err != nil {
		return 0, err
	}
	return id, nil
}

func (c *Checks) Schedule(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return nil
	}
	active, err := c.q.ActiveBatch(ctx)
	if err == nil {
		if _, err := c.Status(ctx, active); err != nil {
			return err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := monitordb.New(tx)
	if err := q.EnsureCheckSchedule(ctx); err != nil {
		return err
	}
	claimed, err := q.AdvanceCheckSchedule(ctx, int64(interval/time.Second))
	if err != nil {
		return err
	}
	if claimed > 0 {
		if _, err := c.submitTx(ctx, tx, "atlas:scheduled-source-check"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (c *Checks) Status(ctx context.Context, id int64) (monitordb.CheckBatchRow, error) {
	batch, err := c.q.CheckBatch(ctx, id)
	if err != nil || batch.Status == "succeeded" || batch.Status == "failed" || !batch.JobID.Valid {
		return batch, err
	}
	job, err := c.queue.JobGet(ctx, batch.JobID.Int64)
	if errors.Is(err, rivertype.ErrNotFound) || err == nil && (job.State == rivertype.JobStateCancelled || job.State == rivertype.JobStateDiscarded) {
		if err := c.q.CompleteBatch(ctx, monitordb.CompleteBatchParams{ID: id, Status: "failed"}); err != nil {
			return batch, err
		}
		return c.q.CheckBatch(ctx, id)
	}
	return batch, err
}

func (c *Checks) Events(ctx context.Context, id, after int64) ([]monitordb.BatchEventsRow, error) {
	return c.q.BatchEvents(ctx, monitordb.BatchEventsParams{BatchID: id, ID: after})
}

type Update struct {
	PublicationID int64
	Layer         string
	State         string
	FederalOnly   bool
	PublishedAt   time.Time
	Problem       *string
}

type ModeHistory struct {
	Layer        string
	State        string
	FederalOnly  bool
	VersionState string
	CheckedAt    time.Time
	PublishedAt  time.Time
}

type Summary struct {
	ModeHistory []ModeHistory
	CheckedAt   *time.Time
	Checked     int
	Unchecked   int
	Updates     []Update
}

func (c *Checks) Summary(ctx context.Context) (Summary, error) {
	installed, err := c.q.InstalledExecutions(ctx)
	if err != nil {
		return Summary{}, err
	}
	checkedAt, err := c.q.LastCompletedCheck(ctx)
	if err != nil {
		return Summary{}, err
	}
	history, err := c.q.VerifiedModeHistory(ctx)
	if err != nil {
		return Summary{}, err
	}
	summary := Summary{Updates: []Update{}, ModeHistory: make([]ModeHistory, 0, len(history))}
	for _, row := range history {
		summary.ModeHistory = append(summary.ModeHistory, ModeHistory{
			Layer: row.PublicationSchema + "." + row.PublicationTable, State: row.State, FederalOnly: row.FederalOnly,
			VersionState: row.VersionState, CheckedAt: row.CheckedAt.Time, PublishedAt: row.PublishedAt.Time,
		})
	}
	if checkedAt.Valid {
		summary.CheckedAt = &checkedAt.Time
	}
	for _, target := range installed {
		measurement, err := c.q.LatestObservation(ctx, target.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			summary.Unchecked++
			continue
		}
		if err != nil {
			return Summary{}, err
		}
		_, compatible, err := c.current(ctx, target.DatasetID, target.State, target.FederalOnly, target.ConfigurationSnapshot)
		if err != nil {
			return Summary{}, err
		}
		if !compatible {
			summary.Unchecked++
			continue
		}
		if measurement.VersionState == "unknown" && !measurement.FailureCategory.Valid {
			summary.Unchecked++
		} else {
			summary.Checked++
		}
		if measurement.UpdateAvailable || measurement.FailureCategory.Valid {
			update := Update{
				PublicationID: target.ID,
				Layer:         target.PublicationSchema + "." + target.PublicationTable,
				State:         target.State, FederalOnly: target.FederalOnly, PublishedAt: target.PublishedAt.Time,
			}
			if measurement.FailureCategory.Valid {
				update.Problem = &measurement.FailureCategory.String
			}
			summary.Updates = append(summary.Updates, update)
		}
	}
	return summary, nil
}

func (c *Checks) current(ctx context.Context, dataset int64, state string, federal bool, data []byte) ([]execution.RevisionSnapshot, bool, error) {
	var saved struct {
		Sources []execution.RevisionSnapshot `json:"sources"`
	}
	if err := json.Unmarshal(data, &saved); err != nil || len(saved.Sources) == 0 {
		return nil, false, nil
	}
	current, err := executiondb.New(c.pool).SelectRevisions(ctx, executiondb.SelectRevisionsParams{
		DatasetID: dataset, State: state, FederalOnly: federal,
	})
	if err != nil {
		return nil, false, err
	}
	sources, compatible := checkSources(saved.Sources, current)
	return sources, compatible, nil
}

func checkSources(installed []execution.RevisionSnapshot, current []executiondb.SelectRevisionsRow) ([]execution.RevisionSnapshot, bool) {
	if len(current) != len(installed) {
		return nil, false
	}
	for i, revision := range current {
		if revision.SourceID != installed[i].SourceID || revision.ProviderID != installed[i].ProviderID ||
			!bytes.Equal(revision.RetrievalFingerprint, installed[i].Fingerprint) {
			return nil, false
		}
		// The installed revision identifies the validator. A new probe must
		// obey the current host allowlist and spacing, even for unchanged data.
		installed[i].RequestPolicy = revision.RequestPolicy
	}
	return installed, true
}

type PermitFactory func(int64, time.Duration) acquisition.Permit

func (c *Checks) Register(policy acquisition.Policy, permits PermitFactory, logger *slog.Logger) func(*river.Workers) error {
	return func(workers *river.Workers) error {
		return river.AddWorkerSafely(workers, &worker{checks: c, policy: policy, permits: permits, logger: logger})
	}
}

type worker struct {
	river.WorkerDefaults[checkJob]
	checks  *Checks
	policy  acquisition.Policy
	permits PermitFactory
	logger  *slog.Logger
}

func (w *worker) Work(ctx context.Context, job *river.Job[checkJob]) (result error) {
	// River distinguishes shutdown cancellation from a failed attempt.
	defer func() {
		if result != nil && errors.Is(ctx.Err(), context.Canceled) {
			result = context.Canceled
		}
	}()
	ctx, span := otel.Tracer("atlas/monitor").Start(ctx, "reference.check_sources")
	defer span.End()
	batchID := job.Args.BatchID
	span.SetAttributes(attribute.Int64("atlas.source_check.batch_id", batchID), attribute.Int64("atlas.job.id", job.ID))
	q := w.checks.q
	total, err := q.CountTargets(ctx, batchID)
	if err != nil {
		return errors.New("source_check_targets_unavailable")
	}
	if err := q.MarkChecking(ctx, monitordb.MarkCheckingParams{ID: batchID, Total: total}); err != nil {
		return errors.New("source_check_status_unavailable")
	}
	targets, err := q.PendingTargets(ctx, batchID)
	if err != nil {
		return errors.New("source_check_targets_unavailable")
	}
	for _, target := range targets {
		observation, err := w.check(ctx, batchID, target)
		if err != nil {
			return errors.New("source_check_interrupted")
		}
		observation.BatchID, observation.ExecutionID = batchID, target.ID
		if err := q.RecordObservation(ctx, observation); err != nil {
			return errors.New("source_observation_not_recorded")
		}
		w.logger.InfoContext(ctx, "source_check_observed", "batch_id", batchID, "execution_id", target.ID,
			"state", target.State, "availability", observation.Availability, "version_state", observation.VersionState,
			"failure_category", observation.FailureCategory.String, "trace_id", span.SpanContext().TraceID().String())
	}
	return w.complete(ctx, job)
}

func (w *worker) complete(ctx context.Context, job *river.Job[checkJob]) error {
	tx, err := w.checks.pool.Begin(ctx)
	if err != nil {
		return errors.New("source_check_completion_unavailable")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	completed, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
	if err != nil || completed.State != rivertype.JobStateCompleted || completed.Attempt != job.Attempt {
		return errors.New("source_check_completion_unavailable")
	}
	if err := monitordb.New(tx).CompleteBatch(ctx, monitordb.CompleteBatchParams{ID: job.Args.BatchID, Status: "succeeded"}); err != nil {
		return errors.New("source_check_completion_unavailable")
	}
	if err := tx.Commit(ctx); err != nil {
		return errors.New("source_check_completion_unavailable")
	}
	return nil
}

func (w *worker) check(ctx context.Context, batchID int64, target monitordb.PendingTargetsRow) (monitordb.RecordObservationParams, error) {
	result := monitordb.RecordObservationParams{Availability: "unknown", VersionState: "unknown"}
	snapshot, compatible, err := w.checks.current(ctx, target.DatasetID, target.State, target.FederalOnly, target.ConfigurationSnapshot)
	if err != nil || !compatible {
		return result, err
	}
	// Shares and services do not supply file validators. Unknown file
	// validators prevent an "unchanged" verdict even for a reachable URL.
	files, unavailable, unknown, changed := 0, false, false, false
	for _, revision := range snapshot {
		var config registry.Config
		if err := json.Unmarshal(revision.Configuration, &config); err != nil {
			return result, nil
		}
		if config.Adapter != registry.DirectHTTP {
			continue
		}
		files++
		resolved, err := config.Resolve(target.State, "")
		if err != nil {
			return result, nil
		}
		remote, err := w.probe(ctx, batchID, revision, resolved.Endpoint)
		if err != nil {
			return result, err
		}
		if remote.FailureCategory != "" {
			if remote.FailureCategory == string(acquisition.UnsupportedProbe) {
				unavailable, unknown = true, true
				continue
			}
			return monitordb.RecordObservationParams{Availability: "unavailable", VersionState: "unknown", FailureCategory: pgtype.Text{String: remote.FailureCategory, Valid: true}}, nil
		}
		installed, err := w.checks.q.InstalledValidator(ctx, monitordb.InstalledValidatorParams{ExecutionID: target.ID, SourceRevisionID: revision.RevisionID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return result, err
		}
		version := acquisition.HTTPVersion{ETag: remote.StrongEtag, LastModified: remote.LastModified.Time}
		switch version.Compare(installed.StrongEtag.String, installed.LastModified.Time) {
		case "unknown":
			unknown = true
		case "changed":
			changed = true
		}
	}
	if files > 0 && !unavailable {
		result.Availability = "available"
	}
	if changed {
		result.VersionState = "changed"
	} else if files > 0 && !unknown {
		result.VersionState = "unchanged"
	}
	return result, nil
}

// Resource identity includes the current provider policy. Changes in host
// access or provider budgets must not reuse a less restrictive result.
func probeKey(revision execution.RevisionSnapshot, endpoint string) []byte {
	h := sha256.New()
	_, _ = h.Write(binary.BigEndian.AppendUint64(nil, uint64(revision.ProviderID)))
	_, _ = h.Write(revision.RequestPolicy)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(endpoint))
	return h.Sum(nil)
}

func (w *worker) probe(ctx context.Context, batchID int64, revision execution.RevisionSnapshot, endpoint string) (monitordb.BatchProbeRow, error) {
	key := monitordb.BatchProbeParams{BatchID: batchID, ResourceDigest: probeKey(revision, endpoint)}
	q := w.checks.q
	remote, err := q.BatchProbe(ctx, key)
	if !errors.Is(err, pgx.ErrNoRows) {
		return remote, err
	}
	remote = w.checkHeaders(ctx, revision, endpoint)
	if err := ctx.Err(); err != nil {
		return remote, err
	}
	if err := q.SaveBatchProbe(ctx, monitordb.SaveBatchProbeParams{BatchID: batchID, ResourceDigest: key.ResourceDigest, StrongEtag: remote.StrongEtag, LastModified: remote.LastModified, FailureCategory: remote.FailureCategory}); err != nil {
		return remote, err
	}
	// A retry after an interrupted worker must use the first saved response.
	return q.BatchProbe(ctx, key)
}

func (w *worker) checkHeaders(ctx context.Context, revision execution.RevisionSnapshot, endpoint string) monitordb.BatchProbeRow {
	var policy struct {
		AllowedHosts     []string `json:"allowed_hosts"`
		MinSpacingMillis int64    `json:"minimum_spacing_millis"`
	}
	if err := json.Unmarshal(revision.RequestPolicy, &policy); err != nil || policy.MinSpacingMillis < 0 || policy.MinSpacingMillis > 60000 {
		return monitordb.BatchProbeRow{FailureCategory: string(acquisition.UnsupportedProbe)}
	}
	client, err := acquisition.NewHTTP(policy.AllowedHosts, w.policy)
	if err != nil {
		return monitordb.BatchProbeRow{FailureCategory: string(acquisition.UnsupportedProbe)}
	}
	client = client.WithPermit(w.permits(revision.ProviderID, time.Duration(max(policy.MinSpacingMillis, 1000))*time.Millisecond))
	defer client.Close()
	remote, err := client.CheckVersion(ctx, endpoint, "")
	if err != nil {
		var failure *acquisition.Failure
		category := "provider_check_failed"
		if errors.As(err, &failure) {
			category = string(failure.Kind)
		}
		return monitordb.BatchProbeRow{FailureCategory: category}
	}
	return monitordb.BatchProbeRow{StrongEtag: remote.ETag, LastModified: pgtype.Timestamptz{Time: remote.LastModified, Valid: !remote.LastModified.IsZero()}}
}
