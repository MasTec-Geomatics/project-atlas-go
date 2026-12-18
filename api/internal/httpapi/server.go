package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/go-chi/chi/v5"
)

type server struct {
	version string
	ready   func(context.Context) error
	catalog CatalogAccess
}

func New(version string, ready func(context.Context) error, catalog CatalogAccess, middlewares ...func(http.Handler) http.Handler) http.Handler {
	handler := server{version: version, ready: ready, catalog: catalog}
	router := chi.NewRouter()
	router.Use(middlewares...)
	if os.Getenv("APP_ENV") == "development" {
		router.Get("/docs", docsHandler("text/html", docsHTML))
		router.Get("/docs/app.js", docsHandler("text/javascript", docsJS))
	}
	router.Get("/api/ready", handler.readiness)
	router.Get("/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		contract, err := rawSpec()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "OpenAPI document unavailable"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(contract)
	})
	return HandlerWithOptions(handler, ChiServerOptions{BaseRouter: router, Middlewares: []MiddlewareFunc{handler.authorizeAdmin}})
}

func (s server) HealthHealthCheck(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		Status  string `json:"status"`
		Name    string `json:"name"`
		Version string `json:"version"`
	}{"OK", "project-atlas-api", s.version})
}

func (s server) ReferenceListStates(w http.ResponseWriter, _ *http.Request) {
	states := geography.States()
	response := make([]StateRead, len(states))
	for i, state := range states {
		response[i] = StateRead{Code: state.Code, Name: state.Name}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s server) readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.ready == nil || s.ready(ctx) != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// These handlers serialize only known types. A write failure means the client disconnected.
	_ = json.NewEncoder(w).Encode(payload)
}
