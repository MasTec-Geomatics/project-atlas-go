package httpapi

import (
	"encoding/json"
	"net/http"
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
			Layer: update.Layer, State: update.State, FederalOnly: update.FederalOnly,
			LastPulled: &update.PublishedAt, Error: update.Problem,
		})
	}
	writeJSON(w, http.StatusOK, SourceChecksRead{
		CheckedAt: summary.CheckedAt, CheckedCount: summary.Checked, UncheckedCount: summary.Unchecked, Updates: updates,
	})
}

func (s server) ReferenceRunSourceChecks(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorize(w, r, identity.OperateLoads)
	if !ok {
		return
	}
	if s.catalog.Checks == nil {
		sourceUnavailable(w)
		return
	}
	ctx := r.Context()
	id, err := s.catalog.Checks.Submit(ctx, actor.Subject)
	if err != nil {
		sourceUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	controller := http.NewResponseController(w)
	encoder := json.NewEncoder(w)
	send := func(event map[string]any) bool {
		return encoder.Encode(event) == nil && controller.Flush() == nil
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var after int64
	var checked int
	for {
		if ctx.Err() != nil {
			return
		}
		batch, err := s.catalog.Checks.Status(ctx, id)
		if err != nil {
			send(map[string]any{"stage": "failed", "error": "Source check status unavailable"})
			return
		}
		events, err := s.catalog.Checks.Events(ctx, id, after)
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
		case <-ticker.C:
		}
	}
}
