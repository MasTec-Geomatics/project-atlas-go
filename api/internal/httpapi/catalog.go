package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
)

type Catalog interface {
	CatalogLayers(context.Context) ([]registrydb.CatalogLayersRow, error)
	CatalogSources(context.Context) ([]registrydb.CatalogSourcesRow, error)
}

type Authorizer interface {
	RecheckStream(context.Context, identity.Subject, identity.Permission) error
	Check(context.Context, string, identity.Permission) (identity.Subject, error)
}

type CatalogAccess struct {
	Admin      *pgxpool.Pool
	Reader     Catalog
	Authorizer Authorizer
	Loads      LoadAccess
	Sources    SourceAccess
	Checks     *monitor.Checks
}

func (s server) ReferenceListLayers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, identity.ViewReference); !ok {
		return
	}
	if s.catalog.Reader == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference catalog unavailable"})
		return
	}
	layers, err := s.catalog.Reader.CatalogLayers(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference catalog unavailable"})
		return
	}
	response := make([]LayerRead, 0, len(layers))
	for _, layer := range layers {
		response = append(response, LayerRead{
			Name: layer.PublicationSchema + "." + layer.PublicationTable, Group: layer.PublicationSchema,
			Title: layer.PublicationTable, HasFederalSource: layer.HasFederal, StateCodes: &layer.StateCodes,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func (s server) ReferenceListSources(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, identity.ViewReference); !ok {
		return
	}
	if s.catalog.Reader == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference catalog unavailable"})
		return
	}
	sources, err := s.catalog.Reader.CatalogSources(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference catalog unavailable"})
		return
	}
	response := make([]SourceRead, 0, len(sources))
	ids := make(map[int64]bool, len(sources))
	for _, source := range sources {
		value, err := sourceRead(source)
		if err != nil || ids[value.Id] {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference catalog unavailable"})
			return
		}
		ids[value.Id] = true
		response = append(response, value)
	}
	writeJSON(w, http.StatusOK, response)
}

func sourceRead(row registrydb.CatalogSourcesRow) (SourceRead, error) {
	var config registry.Config
	if err := json.Unmarshal(row.Configuration, &config); err != nil {
		return SourceRead{}, err
	}
	var state *string
	if row.State.Valid {
		state = &row.State.String
	}
	return revisionRead(row.ApiSourceID, row.PublicationSchema+"."+row.PublicationTable, registry.Revision{
		ID: row.RevisionID, Config: config, State: state, Enabled: row.Enabled, CreatedAt: row.CreatedAt.Time,
	})
}

func revisionRead(apiID int64, layer string, revision registry.Revision) (SourceRead, error) {
	config := revision.Config
	var access string
	switch config.Adapter {
	case registry.DirectHTTP:
		access = "file"
	case registry.ArcGIS, registry.WFS:
		access = "service"
	case registry.GoAnywhere:
		access = "share"
	default:
		return SourceRead{}, errors.New("unknown source adapter")
	}
	read := SourceRead{
		Id: apiID, RevisionId: revision.ID, Layer: layer, State: revision.State, DownloadUrl: config.Endpoint,
		AccessType: access, Format: config.Format, SourceLayer: optional(config.Layer), FileName: optional(config.ArchiveMember),
		ClipToState: config.ClipToState, License: optional(config.License), Attribution: optional(config.Attribution),
		IsEnabled: revision.Enabled, IsHeavy: config.Heavy, UpdatedAt: revision.CreatedAt,
	}
	if revision.State == nil {
		read.ClipToState = registry.FederalClip(layer)
	}
	if config.Keep != nil {
		read.Keep = &config.Keep
	}
	return read, nil
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (s server) authorize(w http.ResponseWriter, r *http.Request, permission identity.Permission) (identity.Subject, bool) {
	if s.catalog.Authorizer == nil {
		writeAuthorizationError(w, identity.ErrUnavailable)
		return identity.Subject{}, false
	}
	subject, err := s.catalog.Authorizer.Check(r.Context(), r.Header.Get("Authorization"), permission)
	if err != nil {
		writeAuthorizationError(w, err)
		return identity.Subject{}, false
	}
	return subject, true
}

// The reference store commits independently. Repeat the live check after
// reading the body and validating the command, just before admitting it.
func (s server) reauthorize(w http.ResponseWriter, r *http.Request, actor identity.Subject, permission identity.Permission) bool {
	if err := s.verifyActor(r, actor, permission); err != nil {
		writeAuthorizationError(w, err)
		return false
	}
	return true
}

func (s server) verifyActor(r *http.Request, actor identity.Subject, permission identity.Permission) error {
	current, err := s.catalog.Authorizer.Check(r.Context(), r.Header.Get("Authorization"), permission)
	if err != nil {
		return err
	}
	if current.EmployeeID != actor.EmployeeID || current.Issuer != actor.Issuer || current.Subject != actor.Subject {
		return identity.ErrForbidden
	}
	return nil
}

func writeAuthorizationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrUnauthenticated):
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": identity.ErrUnauthenticated.Error()})
	case errors.Is(err, identity.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": identity.ErrForbidden.Error()})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "Reference authorization unavailable"})
	}
}
