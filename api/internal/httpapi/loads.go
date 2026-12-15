package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type LoadQueries interface {
	DatasetByName(context.Context, executiondb.DatasetByNameParams) (int64, error)
	RecentExecutions(context.Context) ([]executiondb.RecentExecutionsRow, error)
}

type LoadAccess struct {
	Queries LoadQueries
	Queue   *execution.Store
}

var errUnsupportedLoad = errors.New("selected source is not supported by the configured worker")

func (s server) ReferenceListLoads(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, identity.ViewReference); !ok {
		return
	}
	if s.catalog.Loads.Queries == nil {
		loadUnavailable(w)
		return
	}
	runs, err := s.catalog.Loads.Queries.RecentExecutions(r.Context())
	if err != nil {
		loadUnavailable(w)
		return
	}
	result := make([]LoadRead, 0, len(runs))
	for _, run := range runs {
		item := LoadRead{
			Id: run.ID, Layer: run.PublicationSchema + "." + run.PublicationTable, State: run.State,
			FederalOnly: run.FederalOnly, Status: run.Status, StartedAt: run.StartedAt.Time,
			RowsLoaded: int8Value(run.RowCount), ProgressDone: int8Value(run.ProgressDone), ProgressTotal: int8Value(run.ProgressTotal),
		}
		if run.SourceVersion.Valid {
			item.SourceVersion = &run.SourceVersion.String
		}
		if run.FinishedAt.Valid {
			item.FinishedAt = &run.FinishedAt.Time
		}
		if run.FailureCategory.Valid {
			item.Error = &run.FailureCategory.String
		}
		switch run.CurrentStage {
		case "extract", "persist":
			item.Stage = optional("downloading")
		case "transform":
			item.Stage = optional("unzipping")
		case "transforming":
			item.Stage = optional("transforming")
		case "stage", "validate":
			item.Stage = optional("copying")
		case "publish", "record":
			item.Stage = optional("swapping")
		}
		result = append(result, item)
	}
	writeJSON(w, http.StatusOK, result)
}

func int8Value(value pgtype.Int8) *int64 {
	if value.Valid {
		return &value.Int64
	}
	return nil
}

func (s server) ReferenceStartLoads(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorize(w, r, identity.OperateLoads)
	if !ok {
		return
	}
	loads := s.catalog.Loads
	if loads.Queries == nil || loads.Queue == nil {
		loadUnavailable(w)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	var requested []LoadRequest
	if err := decoder.Decode(&requested); err != nil || len(requested) == 0 || len(requested) > 10000 ||
		decoder.Decode(new(any)) != io.EOF {
		loadProblems(w, []string{"A nonempty batch of layer and state pairs is required"})
		return
	}
	batch, accepted, problems, err := validateBatch(r.Context(), loads.Queries, requested)
	if err != nil {
		loadUnavailable(w)
		return
	}
	if len(problems) != 0 {
		loadProblems(w, problems)
		return
	}
	if _, err := loads.Queue.SubmitValidated(r.Context(), actor.Subject, batch, validateLoadSource); err != nil {
		var pair *execution.BatchError
		if errors.As(err, &pair) {
			for i, request := range batch {
				if request != pair.Request {
					continue
				}
				item := accepted[i]
				switch {
				case errors.Is(err, execution.ErrNoSources):
					loadProblems(w, []string{noSource(item.Layer, item.State, request.FederalOnly)})
				case errors.Is(err, execution.ErrStalePublication):
					loadProblems(w, []string{"The installed publication changed. Check for updates again."})
				case errors.Is(err, execution.ErrPublicationBusy):
					loadProblems(w, []string{fmt.Sprintf("%s in %s is already loading", item.Layer, item.State)})
				case errors.Is(err, errUnsupportedLoad):
					loadProblems(w, []string{fmt.Sprintf("%s in %s: %s", item.Layer, item.State, errUnsupportedLoad)})
				default:
					loadUnavailable(w)
				}
				return
			}
		}
		loadUnavailable(w)
		return
	}
	writeJSON(w, http.StatusAccepted, LoadsStarted{Loads: accepted})
}

func validateBatch(ctx context.Context, q LoadQueries, requested []LoadRequest) ([]execution.Request, []LoadRequest, []string, error) {
	var problems []string
	type selection struct {
		mode     bool
		expected int64
	}
	seen := make(map[[2]string]selection, len(requested))
	requests := make([]execution.Request, 0, len(requested))
	accepted := make([]LoadRequest, 0, len(requested))
	for _, pair := range requested {
		mode := pair.FederalOnly != nil && *pair.FederalOnly
		var expected int64
		if pair.ExpectedPublicationId != nil {
			id, err := strconv.ParseInt(*pair.ExpectedPublicationId, 10, 64)
			if err != nil || id < 1 || strconv.FormatInt(id, 10) != *pair.ExpectedPublicationId {
				problems = append(problems, "Invalid expected publication ID")
				continue
			}
			expected = id
		}
		key := [2]string{pair.Layer, pair.State}
		if prior, exists := seen[key]; exists {
			if prior.mode != mode {
				problems = append(problems, fmt.Sprintf("%s in %s is asked for both with and without federal_only", pair.Layer, pair.State))
			} else if prior.expected != expected {
				problems = append(problems, "Conflicting expected publication IDs")
			}
			continue
		}
		seen[key] = selection{mode, expected}
		if !registry.ValidLayer(pair.Layer) {
			problems = append(problems, fmt.Sprintf("No layer named '%s'", pair.Layer))
			continue
		}
		if _, ok := geography.Lookup(pair.State); !ok {
			problems = append(problems, fmt.Sprintf("Unknown state code '%s'", pair.State))
			continue
		}
		schema, table, _ := strings.Cut(pair.Layer, ".")
		id, err := q.DatasetByName(ctx, executiondb.DatasetByNameParams{PublicationSchema: schema, PublicationTable: table})
		if errors.Is(err, pgx.ErrNoRows) {
			problems = append(problems, noSource(pair.Layer, pair.State, mode))
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		pair.FederalOnly = &mode
		accepted = append(accepted, pair)
		requests = append(requests, execution.Request{DatasetID: id, State: pair.State, FederalOnly: mode, ExpectedPublicationID: expected})
	}
	return requests, accepted, problems, nil
}

func noSource(layer, state string, federal bool) string {
	kind := "source"
	if federal {
		kind = "federal source"
	}
	return fmt.Sprintf("No enabled %s for %s in %s", kind, layer, state)
}

func validateLoadSource(source execution.RevisionSnapshot) error {
	var config registry.Config
	if err := json.Unmarshal(source.Configuration, &config); err != nil {
		return errUnsupportedLoad
	}
	if config.Adapter != registry.DirectHTTP && config.Adapter != registry.ArcGIS && config.Adapter != registry.GoAnywhere && config.Adapter != registry.WFS {
		return errUnsupportedLoad
	}
	if err := config.Validate(); err != nil {
		return errUnsupportedLoad
	}
	return nil
}

func (s server) ReferenceCancelRunningLoad(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.authorize(w, r, identity.OperateLoads); !ok {
		return
	}
	if s.catalog.Loads.Queue == nil {
		loadUnavailable(w)
		return
	}
	err := s.catalog.Loads.Queue.Cancel(r.Context(), id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, nil)
	case errors.Is(err, pgx.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": fmt.Sprintf("There's no load %d.", id)})
	case errors.Is(err, execution.ErrNotCancelable):
		writeJSON(w, http.StatusConflict, map[string]string{
			"detail": fmt.Sprintf("Load %d isn't queued or running, or has started swapping.", id),
		})
	default:
		loadUnavailable(w)
	}
}

func loadProblems(w http.ResponseWriter, problems []string) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string][]string{"detail": problems})
}

func loadUnavailable(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference load service unavailable"})
}
