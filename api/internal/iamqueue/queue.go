// Package iamqueue dispatches Atlas intents into an isolated River schema.
package iamqueue

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

type args struct {
	OperationID string `json:"operation_id"`
}

func (args) Kind() string { return "atlas_iam_v1" }

type worker struct {
	river.WorkerDefaults[args]
	atlas   *pgxpool.Pool
	execute dbtarget.Execute
}

func (w *worker) Work(ctx context.Context, job *river.Job[args]) error {
	if err := dbaccess.Process(ctx, w.atlas, job.Args.OperationID, w.execute); err != nil {
		slog.Error("iam_access_unverified", "job_id", job.ID)
		return errors.New("database access requires reconciliation")
	}
	return nil
}

func newClient(jobs, atlas *pgxpool.Pool, execute dbtarget.Execute) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &worker{atlas: atlas, execute: execute}); err != nil {
		return nil, err
	}
	// Never forward untrusted job arguments or raw database errors to logs.
	return river.NewClient(riverpgxv5.New(jobs), &river.Config{Schema: migrations.IAMJobSchema, Workers: workers, Queues: map[string]river.QueueConfig{"iam": {MaxWorkers: 1}}, JobTimeout: time.Minute, Logger: slog.New(slog.DiscardHandler)})
}

func enqueue(ctx context.Context, c *river.Client[pgx.Tx], job dbaccess.Job) error {
	priority := 3
	if job.Urgent {
		priority = 1
	}
	_, err := c.Insert(ctx, args{OperationID: job.OperationID}, &river.InsertOpts{
		Queue: "iam", Priority: priority, MaxAttempts: 5,
		// A completed operation may later be due for a catalog inspection.
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
		}},
	})
	return err
}

func dispatch(ctx context.Context, c *river.Client[pgx.Tx], atlas *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	pending, err := dbaccess.Pending(ctx, atlas)
	if err != nil {
		return err
	}
	for _, job := range pending {
		if err := enqueue(ctx, c, job); err != nil {
			return err
		}
	}
	return nil
}

func Run(ctx context.Context, jobs, atlas *pgxpool.Pool, execute dbtarget.Execute) error {
	c, err := newClient(jobs, atlas, execute)
	if err != nil {
		return errors.New("invalid IAM queue configuration")
	}
	if err := c.Start(ctx); err != nil {
		return errors.New("IAM queue unavailable")
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if c.StopAndCancel(stop) != nil {
			slog.Error("iam_shutdown_unconfirmed")
		}
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if dispatch(ctx, c, atlas) != nil && ctx.Err() == nil {
			slog.Error("iam_dispatch_unverified")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-c.Stopped():
			return errors.New("IAM queue stopped")
		case <-ticker.C:
		}
	}
}
