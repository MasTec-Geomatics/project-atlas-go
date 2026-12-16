package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
)

func (s server) ReferenceListSourceChecks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, identity.ViewReference); !ok {
		return
	}
	if s.catalog.Checks == nil {
		sourceUnavailable(w)
		return
	}
	summary, err := s.catalog.Checks.Summary(r.Context())
	if err != nil {
		sourceUnavailable(w)
		return
	}
	updates := make([]SourceUpdateRead, 0, len(summary.Updates))
	for _, update := range summary.Updates {
		updates = append(updates, SourceUpdateRead{
			PublicationId: strconv.FormatInt(update.PublicationID, 10),
			Layer:         update.Layer, State: update.State, FederalOnly: update.FederalOnly,
			LastPulled: &update.PublishedAt, Error: update.Problem,
		})
	}
	history := make([]SourceModeHistory, 0, len(summary.ModeHistory))
	for _, entry := range summary.ModeHistory {
		history = append(history, SourceModeHistory{
			Layer: entry.Layer, State: entry.State, FederalOnly: entry.FederalOnly,
			VersionState: SourceModeHistoryVersionState(entry.VersionState), CheckedAt: entry.CheckedAt, LastPulled: entry.PublishedAt,
		})
	}
	writeJSON(w, http.StatusOK, SourceChecksRead{
		ModeHistory: &history,
		CheckedAt:   summary.CheckedAt, CheckedCount: summary.Checked, UncheckedCount: summary.Unchecked, Updates: updates,
	})
}

func (s server) ReferenceRunSourceChecks(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorize(w, r, identity.CheckSources)
	if !ok {
		return
	}
	if s.catalog.Checks == nil {
		sourceUnavailable(w)
		return
	}
	ctx := r.Context()
	id, err := s.catalog.Checks.Submit(ctx, actor.Actor())
	if err != nil {
		sourceUnavailable(w)
		return
	}
	s.streamChecks(w, r, actor, id, time.Minute)
}

// A stalled stream releases the client without cancelling the durable batch.
func (s server) streamChecks(w http.ResponseWriter, r *http.Request, actor identity.Subject, id int64, idle time.Duration) {
	ctx := r.Context()
	checks := s.catalog.Checks
	send := s.streamSender(w, r, actor, identity.CheckSources, idle)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(idle)
	defer deadline.Stop()
	var after int64
	var checked int
	for {
		if ctx.Err() != nil {
			return
		}
		poll, cancel := context.WithTimeout(ctx, 10*time.Second)
		batch, err := checks.Status(poll, id)
		if err != nil {
			cancel()
			send(map[string]any{"stage": "failed", "error": "Source check status unavailable"})
			return
		}
		events, err := checks.Events(poll, id, after)
		cancel()
		if len(events) > 0 {
			deadline.Reset(idle)
		}
		if err != nil {
			send(map[string]any{"stage": "failed", "error": "Source check progress unavailable"})
			return
		}
		for _, event := range events {
			checked++
			after = event.ID
			if !send(map[string]any{
				"stage": "checking", "checked": checked, "total": batch.Total,
				"layer": event.PublicationSchema + "." + event.PublicationTable, "state": event.State,
			}) {
				return
			}
		}
		switch batch.Status {
		case "succeeded":
			send(map[string]any{"stage": "done", "checked": checked, "total": batch.Total})
			return
		case "failed":
			send(map[string]any{"stage": "failed", "error": "Source check execution failed"})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			message := "No progress received. The source check is still running."
			if batch.Status == "queued" {
				message = "The source check is still queued. Check worker availability."
			}
			send(map[string]any{"stage": "failed", "error": message})
			return
		case <-ticker.C:
		}
	}
}

func (s server) streamSender(w http.ResponseWriter, r *http.Request, actor identity.Subject, permission identity.Permission, idle time.Duration) func(any) bool {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	encoder := json.NewEncoder(w)
	started := false
	return func(event any) bool {
		if r.Context().Err() != nil {
			return false
		}
		// Every event needs a fresh decision even within a single poll.
		// After the first flush the HTTP status and NDJSON frame are fixed.
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		err := s.catalog.Authorizer.RecheckStream(ctx, actor, permission)
		cancel()
		if err != nil {
			if !started {
				writeAuthorizationError(w, err)
			}
			return false
		}
		if err := controller.SetWriteDeadline(time.Now().Add(idle)); err != nil {
			return false
		}
		if encoder.Encode(event) != nil || controller.Flush() != nil {
			return false
		}
		started = true
		return controller.SetWriteDeadline(time.Time{}) == nil
	}
}
