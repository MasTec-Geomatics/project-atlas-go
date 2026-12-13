package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestPythonResponses(t *testing.T) {
	handler := New("0.1.0", nil, CatalogAccess{})
	for path, fixture := range map[string]string{
		"/api/health": "health", "/api/v1/reference/states": "states",
	} {
		t.Run(path, func(t *testing.T) {
			expected, err := os.ReadFile("testdata/" + fixture + ".json")
			if err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("unexpected status or headers: %d %v", recorder.Code, recorder.Header())
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, expected); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(compact.Bytes(), bytes.TrimSpace(recorder.Body.Bytes())) {
				t.Errorf("response differs from Python fixture: %s", recorder.Body)
			}
		})
	}
}

func TestReadinessRedactsDatabaseFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"ready", nil, http.StatusOK},
		{"offline", errors.New("private host"), http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := New("test", func(context.Context) error { return tc.err }, CatalogAccess{})
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/ready", nil))
			if recorder.Code != tc.status || bytes.Contains(recorder.Body.Bytes(), []byte("private host")) {
				t.Fatalf("unexpected readiness response: %d %s", recorder.Code, recorder.Body)
			}
		})
	}
}
