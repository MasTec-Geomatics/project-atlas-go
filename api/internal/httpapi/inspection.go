package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func (s server) ReferenceCheckSource(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorize(w, r, identity.InspectSources)
	if !ok {
		return
	}
	checks := s.catalog.Checks
	if checks == nil {
		sourceUnavailable(w)
		return
	}
	body := CheckRequest{AccessType: new("file")}
	if err := decodeSource(w, r, &body); err != nil || body.AccessType == nil {
		sourceError(w, registry.ErrSourceConfiguration, 0)
		return
	}
	draft := registry.LegacySource{Layer: body.Layer, State: &body.State, URL: body.DownloadUrl, AccessType: *body.AccessType}
	if body.Format != nil {
		draft.Format = *body.Format
	}
	if body.FileName != nil {
		draft.FileName = *body.FileName
	}
	if body.SourceLayer != nil {
		draft.SourceLayer = *body.SourceLayer
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if !s.reauthorize(w, r, actor, identity.InspectSources) {
		return
	}
	id, err := checks.SubmitInspection(ctx, actor.Actor(), draft)
	if err != nil {
		sourceError(w, err, 0)
		return
	}
	if !s.streamInspection(ctx, w, r, id, actor) {
		// Draft checks have no consumer after disconnect, unlike durable update batches.
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if err := checks.CancelInspection(cleanup, id); err != nil {
			slog.WarnContext(cleanup, "could not cancel inspection", "job_id", id)
		}
	}
}

func (s server) streamInspection(ctx context.Context, w http.ResponseWriter, r *http.Request, id int64, actor identity.Subject) bool {
	// An inspection deadline still allows a final authorized timeout event.
	send := s.streamSender(w, r, actor, identity.InspectSources, time.Minute)
	checks := s.catalog.Checks
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var previous []monitor.InspectionEvent
	for {
		poll, stop := context.WithTimeout(ctx, 10*time.Second)
		events, err := checks.InspectionStatus(poll, id)
		stop()
		if err != nil {
			send(monitor.InspectionEvent{Stage: "failed", Error: "Inspection status unavailable or timed out."})
			return false
		}
		for i, event := range events {
			if i < len(previous) && sameProgress(previous[i], event) {
				continue
			}
			if !send(event) {
				return false
			}
			if event.Stage == "done" || event.Stage == "failed" {
				return true
			}
		}
		previous = events
		select {
		case <-ctx.Done():
			send(monitor.InspectionEvent{Stage: "failed", Error: "Inspection stopped or timed out."})
			return false
		case <-ticker.C:
		}
	}
}

func sameProgress(a, b monitor.InspectionEvent) bool {
	equal := func(x, y *int64) bool { return x == y || (x != nil && y != nil && *x == *y) }
	return a.Stage == b.Stage && equal(a.Done, b.Done) && equal(a.Total, b.Total)
}
