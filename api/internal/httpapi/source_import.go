package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func (s server) ReferenceImportSources(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorize(w, r, identity.MaintainSources)
	if !ok {
		return
	}
	store := s.catalog.Sources.Store
	if store == nil {
		sourceUnavailable(w)
		return
	}
	sources, apply, err := decodeImport(w, r)
	if err != nil {
		sourceError(w, registry.ErrSourceConfiguration, 0)
		return
	}
	results, err := store.ImportSources(r.Context(), actor.Subject, sources, apply)
	if err != nil {
		sourceError(w, err, 0)
		return
	}
	applied := apply && !slices.Contains(results, "invalid") && !slices.Contains(results, "conflict")
	writeJSON(w, http.StatusOK, SourceImportResult{Results: results, Applied: applied})
}

func decodeImport(w http.ResponseWriter, r *http.Request) ([]registry.LegacySource, bool, error) {
	// Decode entries separately so a malformed definition gets a row number
	// and prevents the entire transaction from committing.
	var body struct {
		Apply   *bool             `json:"apply"`
		Sources []json.RawMessage `json:"sources"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || body.Apply == nil || len(body.Sources) == 0 || len(body.Sources) > 500 || decoder.Decode(new(any)) != io.EOF {
		return nil, false, registry.ErrSourceConfiguration
	}
	sources := make([]registry.LegacySource, len(body.Sources))
	for i, raw := range body.Sources {
		sources[i] = importDefinition(raw)
	}
	return sources, *body.Apply, nil
}

func importDefinition(raw json.RawMessage) registry.LegacySource {
	var source SourceCreate
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 128<<10 || decoder.Decode(&source) != nil {
		return registry.LegacySource{}
	}
	// Go silently converts null to zero values in string arrays and treats
	// null flags as omitted. PostgreSQL jsonb cannot store a NUL character.
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return registry.LegacySource{}
	}
	for key, value := range fields {
		if value == nil {
			switch strings.ToLower(key) {
			case "state", "license", "attribution", "source_layer", "file_name", "keep":
				continue
			}
		}
		if !validImportValue(value) {
			return registry.LegacySource{}
		}
	}
	return legacySource(source)
}

func validImportValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return !strings.ContainsRune(v, 0)
	case []any:
		for _, item := range v {
			if !validImportValue(item) {
				return false
			}
		}
	case map[string]any:
		for _, item := range v {
			if !validImportValue(item) {
				return false
			}
		}
	}
	return true
}
