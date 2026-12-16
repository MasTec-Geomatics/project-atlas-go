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
	actor, ok := s.authorize(w, r, identity.ImportSources)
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
	if !s.reauthorize(w, r, actor, identity.ImportSources) {
		return
	}
	results, err := store.ImportSources(r.Context(), actor.Actor(), sources, apply)
	if err != nil {
		sourceError(w, err, 0)
		return
	}
	applied := apply && !slices.Contains(results, "invalid") && !slices.Contains(results, "conflict")
	writeJSON(w, http.StatusOK, SourceImportResult{Results: results, Applied: applied})
}

func decodeImport(w http.ResponseWriter, r *http.Request) ([]registry.LegacySource, bool, error) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	fields, ok := importFields(decoder, true)
	if !ok || len(fields) != 2 || decoder.Decode(new(any)) != io.EOF {
		return nil, false, registry.ErrSourceConfiguration
	}
	var apply *bool
	var rows []json.RawMessage
	if json.Unmarshal(fields["apply"], &apply) != nil || apply == nil ||
		json.Unmarshal(fields["sources"], &rows) != nil || len(rows) == 0 || len(rows) > 500 {
		return nil, false, registry.ErrSourceConfiguration
	}
	sources := make([]registry.LegacySource, len(rows))
	for i, raw := range rows {
		sources[i] = importDefinition(raw)
	}
	return sources, *apply, nil
}

// Go merges repeated map properties when decoding into SourceCreate, but
// replaces them in map[string]any. Reject duplicates before either can hide
// a value. Struct fields are case insensitive, provider field names are exact.
func importFields(decoder *json.Decoder, fold bool) (map[string]json.RawMessage, bool) {
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || strings.ContainsRune(key, 0) {
			return nil, false
		}
		if fold {
			key = strings.ToLower(strings.ToUpper(key))
		}
		var raw json.RawMessage
		if _, exists := fields[key]; exists || decoder.Decode(&raw) != nil {
			return nil, false
		}
		fields[key] = raw
	}
	end, err := decoder.Token()
	return fields, err == nil && end == json.Delim('}')
}

func importDefinition(raw json.RawMessage) registry.LegacySource {
	var source SourceCreate
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 128<<10 || decoder.Decode(&source) != nil {
		return registry.LegacySource{}
	}
	fields, ok := importFields(json.NewDecoder(bytes.NewReader(raw)), true)
	if !ok {
		return registry.LegacySource{}
	}
	for key, value := range fields {
		if string(value) == "null" {
			switch key {
			case "state", "license", "attribution", "source_layer", "file_name", "keep":
				continue
			}
			return registry.LegacySource{}
		}
		if key == "keep" {
			if !validImportFilters(value) {
				return registry.LegacySource{}
			}
			continue
		}
		if value[0] == '"' {
			var text string
			if json.Unmarshal(value, &text) != nil || strings.ContainsRune(text, 0) {
				return registry.LegacySource{}
			}
		}
	}
	return legacySource(source)
}

func validImportFilters(raw json.RawMessage) bool {
	fields, ok := importFields(json.NewDecoder(bytes.NewReader(raw)), false)
	if !ok {
		return false
	}
	for _, value := range fields {
		// Decoding directly into []string would turn null into an empty string.
		var options []*string
		if json.Unmarshal(value, &options) != nil || options == nil {
			return false
		}
		for _, option := range options {
			if option == nil || strings.ContainsRune(*option, 0) {
				return false
			}
		}
	}
	return true
}
