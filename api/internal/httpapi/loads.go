package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type LoadQueries interface {
	BatchTargets(context.Context) ([]executiondb.BatchTargetsRow, error)
	ActiveLoadScopes(context.Context) ([]executiondb.ActiveLoadScopesRow, error)
	RecentExecutions(context.Context) ([]executiondb.RecentExecutionsRow, error)
}

type LoadAccess struct {
	Queries LoadQueries
	Queue   *execution.Store
}

const invalidURLMessage = "The provider URL is invalid. Check the source link."

var (
	errInvalidSourceURL = errors.New("invalid provider URL")
	errUnsupportedLoad  = errors.New("selected source is not supported by the configured worker")
)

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
		if run.EmptyCoverage {
			item.RowsLoaded = new(int64)
		}
		item.SourceVersion = optional(run.SourceVersion)
		if run.FinishedAt.Valid {
			item.FinishedAt = &run.FinishedAt.Time
		}
		if run.FailureCategory.Valid {
			item.Error = optional(execution.FailureMessage(run.FailureCategory.String))
		}
		item.Stage = loadStage(run.CurrentStage)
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
	actor, ok := s.authorize(w, r, identity.SubmitLoads)
	if !ok {
		return
	}
	loads := s.catalog.Loads
	if loads.Queries == nil || loads.Queue == nil {
		loadUnavailable(w)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	var raw []json.RawMessage
	if err := decoder.Decode(&raw); err != nil || len(raw) == 0 || len(raw) > 10000 ||
		decoder.Decode(new(any)) != io.EOF {
		loadProblems(w, []string{"A nonempty batch of layer and state pairs is required"})
		return
	}
	requested, invalid := decodeLoadPairs(raw)
	if len(invalid) > 0 {
		loadProblems(w, invalid)
		return
	}
	// Validation itself reveals catalog coverage and active loads.
	if !s.reauthorize(w, r, actor, identity.SubmitLoads) {
		return
	}
	batch, accepted, problems, err := validateBatch(r.Context(), loads.Queries, requested)
	if err != nil {
		loadUnavailable(w)
		return
	}
	if !s.reauthorize(w, r, actor, identity.SubmitLoads) {
		return
	}
	if len(problems) != 0 {
		loadProblems(w, problems)
		return
	}
	if _, err := loads.Queue.SubmitValidated(r.Context(), actor.Actor(), batch, validateLoadSource); err != nil {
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
				case errors.Is(err, errInvalidSourceURL):
					loadProblems(w, []string{fmt.Sprintf("%s in %s: %s", item.Layer, item.State, invalidURLMessage)})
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

// JSON null must not silently turn a conditional refresh into an unconditional load.
func decodeLoadPairs(raw []json.RawMessage) ([]LoadRequest, []string) {
	pairs := make([]LoadRequest, len(raw))
	var invalid []string
	for i, body := range raw {
		var fields struct {
			ExpectedPublicationID json.RawMessage `json:"expected_publication_id"`
			FederalOnly           json.RawMessage `json:"federal_only"`
		}
		if json.Unmarshal(body, &fields) != nil || json.Unmarshal(body, &pairs[i]) != nil ||
			pairs[i].Layer == "" || pairs[i].State == "" ||
			(pairs[i].ExpectedPublicationId == nil && fields.ExpectedPublicationID != nil) ||
			(pairs[i].FederalOnly == nil && fields.FederalOnly != nil) {
			invalid = append(invalid, fmt.Sprintf("Invalid load at position %d. Check the layer, state, federal_only flag and expected publication ID.", i+1))
		}
	}
	return pairs, invalid
}

type loadKey struct{ layer, state string }

func uniqueLoads(requested []LoadRequest) ([]LoadRequest, []string) {
	order := make([]loadKey, 0, len(requested))
	pairs := make(map[loadKey]LoadRequest, len(requested))
	conflicts := make(map[loadKey]string)
	for _, pair := range requested {
		key := loadKey{pair.Layer, pair.State}
		mode := pair.FederalOnly != nil && *pair.FederalOnly
		pair.FederalOnly = &mode
		if prior, exists := pairs[key]; exists {
			if *prior.FederalOnly != mode {
				conflicts[key] = fmt.Sprintf("%s in %s is asked for both with and without federal_only", pair.Layer, pair.State)
			} else if conflicts[key] == "" && !samePublication(prior.ExpectedPublicationId, pair.ExpectedPublicationId) {
				conflicts[key] = "Conflicting expected publication IDs"
			}
		} else {
			order = append(order, key)
		}
		pairs[key] = pair
	}
	result := make([]LoadRequest, 0, len(order))
	var problems []string
	for _, key := range order {
		if message := conflicts[key]; message != "" {
			problems = append(problems, message)
		}
		result = append(result, pairs[key])
	}
	return result, problems
}

func samePublication(a, b *string) bool { return a == b || (a != nil && b != nil && *a == *b) }

type loadTarget struct {
	id      int64
	problem error
}

func validateBatch(ctx context.Context, q LoadQueries, requested []LoadRequest) ([]execution.Request, []LoadRequest, []string, error) {
	rows, err := q.BatchTargets(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	targets := make(map[loadKey]loadTarget)
	for _, row := range rows {
		key := loadKey{row.PublicationSchema + "." + row.PublicationTable, row.State}
		if targets[key].problem == nil {
			targets[key] = loadTarget{row.DatasetID, validateLoadSource(execution.RevisionSnapshot{Configuration: row.Configuration})}
		}
	}
	accepted, problems := uniqueLoads(requested)
	requests := make([]execution.Request, 0, len(accepted))
	for _, pair := range accepted {
		request, problem := planLoad(pair, targets)
		if problem != "" {
			problems = append(problems, problem)
		}
		requests = append(requests, request)
	}
	if len(problems) > 0 {
		return nil, nil, problems, nil
	}
	// Report all busy pairs together. The unique index still arbitrates races.
	active, err := q.ActiveLoadScopes(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	busy := make(map[executiondb.ActiveLoadScopesRow]bool, len(active))
	for _, scope := range active {
		busy[scope] = true
	}
	for i, request := range requests {
		if busy[executiondb.ActiveLoadScopesRow{DatasetID: request.DatasetID, State: request.State}] {
			problems = append(problems, fmt.Sprintf("%s in %s is already loading", accepted[i].Layer, request.State))
		}
	}
	return requests, accepted, problems, nil
}

func planLoad(pair LoadRequest, targets map[loadKey]loadTarget) (execution.Request, string) {
	request := execution.Request{State: pair.State, FederalOnly: *pair.FederalOnly}
	if pair.ExpectedPublicationId != nil {
		id, err := strconv.ParseInt(*pair.ExpectedPublicationId, 10, 64)
		if err != nil || id < 1 || strconv.FormatInt(id, 10) != *pair.ExpectedPublicationId {
			return request, "Invalid expected publication ID"
		}
		request.ExpectedPublicationID = id
	}
	if !registry.ValidLayer(pair.Layer) {
		return request, fmt.Sprintf("No layer named '%s'", pair.Layer)
	}
	if _, ok := geography.Lookup(pair.State); !ok {
		return request, fmt.Sprintf("Unknown state code '%s'", pair.State)
	}
	target, ok := targets[loadKey{pair.Layer, pair.State}]
	if !ok || request.FederalOnly {
		target, ok = targets[loadKey{pair.Layer, ""}]
	}
	if !ok {
		return request, noSource(pair.Layer, pair.State, request.FederalOnly)
	}
	if errors.Is(target.problem, errInvalidSourceURL) {
		return request, fmt.Sprintf("%s in %s: %s", pair.Layer, pair.State, invalidURLMessage)
	}
	if target.problem != nil {
		return request, fmt.Sprintf("%s in %s: %s", pair.Layer, pair.State, target.problem)
	}
	request.DatasetID = target.id
	return request, ""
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
		if u, parseErr := url.Parse(config.Endpoint); parseErr != nil || u.User != nil || u.Scheme != "https" || u.Hostname() == "" {
			return errInvalidSourceURL
		}
		return errUnsupportedLoad
	}
	return nil
}

func (s server) ReferenceCancelRunningLoad(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.authorize(w, r, identity.CancelLoads); !ok {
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

func loadStage(stage string) *string {
	switch stage {
	case "extract", "persist":
		return optional("downloading")
	case "transform":
		return optional("unzipping")
	case "transforming":
		return optional("transforming")
	case "stage", "validate", "record":
		return optional("copying")
	case "publish":
		return optional("swapping")
	}
	return nil
}
