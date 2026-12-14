package telemetry_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/httpapi"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/telemetry"
	"github.com/go-chi/chi/v5"
)

func TestHTTPObservesRecoveredRequests(t *testing.T) {
	var logs bytes.Buffer
	instrument, err := telemetry.HTTP(slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	router := httpapi.New("test", func(context.Context) error { panic("sensitive panic") }, httpapi.CatalogAccess{}, instrument)
	for _, tc := range []struct {
		path   string
		status int
	}{{"/api/health", 200}, {"/api/ready", 500}} {
		logs.Reset()
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if strings.Contains(logs.String(), "handler_panic=true") != (tc.status == 500) {
			t.Error("incorrect handler panic marker")
		}
		if response.Code != tc.status || !strings.Contains(logs.String(), "route="+tc.path) || strings.Contains(response.Body.String()+logs.String(), "sensitive panic") {
			t.Fatalf("unexpected response status %d or telemetry for %s", response.Code, tc.path)
		}
	}
}

func TestPanicAfterWriteAbortsStream(t *testing.T) {
	var logs bytes.Buffer
	instrument, err := telemetry.HTTP(slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Use(instrument)
	router.Get("/stream", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK); panic("sensitive panic") })
	response := httptest.NewRecorder()
	defer func() {
		if recover() != http.ErrAbortHandler || response.Body.Len() != 0 || !strings.Contains(logs.String(), "status=500") {
			t.Fatal("committed response must abort and report the failure")
		}
	}()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stream", nil))
}
