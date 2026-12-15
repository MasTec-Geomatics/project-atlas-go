package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/inspection"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type inspectionJob struct {
	Request  inspection.Request
	Actor    string
	Deadline time.Time
}

func (inspectionJob) Kind() string { return "reference_inspection_v1" }

type InspectionEvent struct {
	Stage  string             `json:"stage"`
	Done   *int64             `json:"progress_done,omitempty"`
	Total  *int64             `json:"progress_total,omitempty"`
	Result *inspection.Result `json:"result,omitempty"`
	Error  string             `json:"error,omitempty"`
}

func (c *Checks) SubmitInspection(ctx context.Context, actor string, draft registry.LegacySource) (int64, error) {
	config, host, err := draft.InspectionConfig()
	if err != nil {
		return 0, err
	}
	providers, err := registrydb.New(c.pool).ProvidersForHost(ctx, host)
	if err != nil {
		return 0, err
	}
	if len(providers) != 1 {
		return 0, registry.ErrSourceConfiguration
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, errors.New("inspection requires a deadline")
	}
	job, err := c.queue.Insert(ctx, inspectionJob{Actor: actor, Deadline: deadline, Request: inspection.Request{
		State: *draft.State, Config: config, ProviderID: providers[0],
	}}, &river.InsertOpts{MaxAttempts: 1, Priority: 1})
	if err != nil {
		return 0, err
	}
	return job.Job.ID, nil
}

type inspectionWorker struct {
	river.WorkerDefaults[inspectionJob]
	checks  *Checks
	inspect inspection.Inspect
}

func (c *Checks) RegisterInspection(inspect inspection.Inspect) func(*river.Workers) error {
	return func(workers *river.Workers) error {
		return river.AddWorkerSafely(workers, &inspectionWorker{checks: c, inspect: inspect})
	}
}

func (w *inspectionWorker) Work(ctx context.Context, job *river.Job[inspectionJob]) error {
	ctx, cancel := context.WithDeadline(ctx, job.Args.Deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Keep the latest observation of each phase so even a fast job can be
	// replayed on the next poll without retaining a per-chunk event log.
	events := make([]InspectionEvent, 0, 4)
	var last time.Time
	var updateErr error
	report := func(stage string, done, total int64) {
		if updateErr != nil {
			return
		}
		event := InspectionEvent{Stage: stage}
		if done >= 0 {
			event.Done = &done
		}
		if total >= 0 {
			event.Total = &total
		}
		if n := len(events); n > 0 && events[n-1].Stage == stage {
			events[n-1] = event
			if time.Since(last) < 500*time.Millisecond {
				return
			}
		} else if n < 3 {
			events = append(events, event)
		} else {
			return
		}
		last = time.Now()
		_, updateErr = w.checks.queue.JobUpdate(ctx, job.ID, &river.JobUpdateParams{Output: events})
		if updateErr != nil {
			cancel()
		}
	}
	result, err := w.inspect(ctx, job.Args.Request, report)
	if updateErr != nil {
		return errors.New("inspection progress unavailable")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	terminal := InspectionEvent{Stage: "done", Result: &result}
	if payload, encodeErr := json.Marshal(terminal); encodeErr != nil || len(payload) >= 2<<20 {
		terminal = InspectionEvent{Stage: "failed", Error: "Dataset metadata exceeds the inspection limit."}
	}
	if err != nil {
		message := "Unable to inspect this link. Check the provider, sample state, format and file or layer name."
		if category := execution.FailureCategory(err, ""); category != "" {
			message = execution.FailureMessage(category)
		}
		terminal = InspectionEvent{Stage: "failed", Error: message}
	}
	return river.RecordOutput(ctx, append(events, terminal))
}

func (c *Checks) InspectionStatus(ctx context.Context, id int64) ([]InspectionEvent, error) {
	job, err := c.queue.JobGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if job.State == rivertype.JobStateCancelled || job.State == rivertype.JobStateDiscarded {
		return nil, errors.New("inspection stopped")
	}
	var events []InspectionEvent
	if data := job.Output(); len(data) > 0 {
		if err := json.Unmarshal(data, &events); err != nil {
			return nil, err
		}
	}
	if job.State == rivertype.JobStateCompleted && (len(events) == 0 || (events[len(events)-1].Stage != "done" && events[len(events)-1].Stage != "failed")) {
		return nil, errors.New("missing inspection result")
	}
	return events, nil
}

func (c *Checks) CancelInspection(ctx context.Context, id int64) error {
	_, err := c.queue.JobCancel(ctx, id)
	return err
}
