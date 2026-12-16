package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
	"github.com/jackc/pgx/v5"
)

type SourceAccess struct {
	Index interface {
		ActiveSource(context.Context, int64) (registrydb.ActiveSourceRow, error)
	}
	Store *registry.Store
}

func (s server) ReferenceCreateSource(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorize(w, r, identity.EditSources)
	if !ok {
		return
	}
	access := s.catalog.Sources
	if access.Store == nil {
		sourceUnavailable(w)
		return
	}
	var body SourceCreate
	if err := decodeSource(w, r, &body); err != nil {
		sourceError(w, registry.ErrSourceConfiguration, 0)
		return
	}
	if !s.reauthorize(w, r, actor, identity.EditSources) {
		return
	}
	created, err := access.Store.CreateCompatible(r.Context(), actor.Actor(), legacySource(body))
	if err != nil {
		sourceError(w, err, 0)
		return
	}
	respondSource(w, created.APIID, body.Layer, created.Revision, http.StatusCreated)
}

func (s server) ReferenceUpdateSource(w http.ResponseWriter, r *http.Request, id int64) {
	actor, ok := s.authorize(w, r, identity.EditSources)
	if !ok {
		return
	}
	access := s.catalog.Sources
	if access.Store == nil || access.Index == nil {
		sourceUnavailable(w)
		return
	}
	var patch map[string]json.RawMessage
	if err := decodeSource(w, r, &patch); err != nil || patch == nil {
		sourceError(w, registry.ErrSourceConfiguration, id)
		return
	}
	// A slow body may outlive access. Even missing and stale responses
	// disclose source state, so check before looking up the revision.
	if !s.reauthorize(w, r, actor, identity.EditSources) {
		return
	}
	row, err := access.Index.ActiveSource(r.Context(), id)
	if err != nil {
		sourceError(w, err, id)
		return
	}
	// Legacy v1 patches have no read token. Still fence concurrent writes
	// between this read and the locked revision check in Store.Revise.
	expected := row.RevisionID
	if raw, supplied := patch["revision_id"]; supplied {
		expected = 0
		if err := json.Unmarshal(raw, &expected); err != nil || expected < 1 {
			sourceError(w, fmt.Errorf("%w: revision_id must be positive", registry.ErrSourceConfiguration), id)
			return
		}
		if row.RevisionID != expected {
			sourceError(w, registry.ErrStaleRevision, id)
			return
		}
	}
	current, err := sourceRead(registrydb.CatalogSourcesRow(row))
	if err != nil {
		sourceUnavailable(w)
		return
	}
	updated, err := mergeSourcePatch(current, patch)
	if err != nil {
		sourceError(w, err, id)
		return
	}
	config, err := registry.FromCompatible(legacySource(updated))
	if err != nil {
		sourceError(w, err, id)
		return
	}
	var original registry.Config
	if err := json.Unmarshal(row.Configuration, &original); err != nil {
		sourceUnavailable(w)
		return
	}
	config.FieldMapping = original.FieldMapping
	// The API shows the effective federal policy. Preserve the stored flag
	// so editing metadata cannot invalidate a legacy retrieval fingerprint.
	if current.State == nil {
		config.ClipToState = original.ClipToState
	}
	if !s.reauthorize(w, r, actor, identity.EditSources) {
		return
	}
	revision, err := access.Store.Revise(r.Context(), actor.Actor(), row.ID, expected, updated.State, stateEnabled(updated.IsEnabled), config)
	if err != nil {
		sourceError(w, err, id)
		return
	}
	respondSource(w, id, current.Layer, revision, http.StatusOK)
}

func mergeSourcePatch(current SourceRead, patch map[string]json.RawMessage) (SourceCreate, error) {
	before, err := json.Marshal(current)
	if err != nil {
		return SourceCreate{}, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(before, &values); err != nil {
		return SourceCreate{}, err
	}
	for key, value := range patch {
		switch key {
		case "download_url", "access_type", "format", "clip_to_state", "is_enabled", "is_heavy":
			if string(value) == "null" {
				return SourceCreate{}, fmt.Errorf("%w: %s requires a value", registry.ErrSourceConfiguration, key)
			}
			values[key] = value
		case "source_layer", "file_name", "keep", "license", "attribution":
			values[key] = value
		}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return SourceCreate{}, err
	}
	var result SourceCreate
	if err := json.Unmarshal(encoded, &result); err != nil {
		return SourceCreate{}, registry.ErrSourceConfiguration
	}
	return result, nil
}

func respondSource(w http.ResponseWriter, id int64, layer string, revision registry.Revision, status int) {
	result, err := revisionRead(id, layer, revision)
	if err != nil {
		sourceUnavailable(w)
		return
	}
	writeJSON(w, status, result)
}

func legacySource(body SourceCreate) registry.LegacySource {
	value := func(input *string) string {
		if input == nil {
			return ""
		}
		return *input
	}
	source := registry.LegacySource{
		Layer: body.Layer, State: body.State, URL: body.DownloadUrl, AccessType: body.AccessType, Format: body.Format,
		SourceLayer: value(body.SourceLayer), FileName: value(body.FileName), License: value(body.License), Attribution: value(body.Attribution),
		ClipToState: body.ClipToState != nil && *body.ClipToState, Heavy: body.IsHeavy != nil && *body.IsHeavy, Enabled: stateEnabled(body.IsEnabled),
	}
	if body.Keep != nil {
		source.Keep = *body.Keep
	}
	return source
}

func stateEnabled(value *bool) bool { return value == nil || *value }

func decodeSource(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return registry.ErrSourceConfiguration
	}
	return nil
}

func sourceError(w http.ResponseWriter, err error, id int64) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": fmt.Sprintf("No source with id %d", id)})
	case errors.Is(err, registry.ErrStaleRevision):
		writeJSON(w, http.StatusConflict, map[string]string{"detail": err.Error()})
	case errors.Is(err, registry.ErrSourceConfiguration):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
	default:
		sourceUnavailable(w)
	}
}

func sourceUnavailable(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference source service unavailable"})
}
