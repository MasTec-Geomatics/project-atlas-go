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

func TestPublishedContractOperationIDs(t *testing.T) {
	type operation struct {
		OperationID string `json:"operationId"`
		Responses   map[string]struct {
			Content map[string]json.RawMessage `json:"content"`
		} `json:"responses"`
	}
	type contract struct {
		Paths map[string]map[string]operation `json:"paths"`
	}
	content, err := os.ReadFile("../../../contracts/baseline/python-openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var baseline contract
	if err := json.Unmarshal(content, &baseline); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	New("test", nil, CatalogAccess{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("embedded contract returned %d", recorder.Code)
	}
	var actual contract
	if err := json.Unmarshal(recorder.Body.Bytes(), &actual); err != nil {
		t.Fatal(err)
	}
	// Bulk import extends the Python contract. Check it separately before comparing legacy routes.
	const importPath = "/api/v1/reference/sources/import"
	methods := actual.Paths[importPath]
	if len(methods) != 1 || methods["post"].OperationID != "reference-import_sources" || methods["post"].Responses["200"].Content["application/json"] == nil {
		t.Fatal("missing bulk import operation")
	}
	delete(actual.Paths, importPath)
	for path, methods := range map[string]map[string]string{
		"/api/v1/iam/database":                   {"post": "IAMChangeDatabase"},
		"/api/v1/iam/database/self":              {"get": "IAMGetOwnDatabase"},
		"/api/v1/iam/database/credential":        {"post": "IAMDatabaseCredential"},
		"/api/v1/iam/employees/{id}/database":    {"get": "IAMGetDatabase"},
		"/api/v1/iam/employees":                  {"get": "IAMListEmployees", "post": "IAMChangeEmployee"},
		"/api/v1/iam/employees/{id}/access":      {"get": "IAMGetAccess"},
		"/api/v1/iam/employees/{id}/links":       {"get": "IAMListLinks"},
		"/api/v1/iam/employees/{id}/enrollments": {"get": "IAMListEnrollments"},
		"/api/v1/iam/enrollments/prove":          {"post": "IAMProveEnrollment"},
		"/api/v1/iam/roles":                      {"get": "IAMListRoles", "post": "IAMChangeRole"},
		"/api/v1/iam/permissions":                {"get": "IAMListPermissions"},
		"/api/v1/iam/audit":                      {"get": "IAMListAudit"},
	} {
		if len(actual.Paths[path]) != len(methods) {
			t.Fatalf("unexpected method count for %s", path)
		}
		for method, id := range methods {
			if actual.Paths[path][method].OperationID != id {
				t.Fatalf("missing %s %s operation %s", method, path, id)
			}
		}
		delete(actual.Paths, path)
	}
	if len(actual.Paths) != len(baseline.Paths) {
		t.Fatalf("unexpected route count %d", len(actual.Paths))
	}
	for path, methods := range actual.Paths {
		for method, current := range methods {
			legacy := baseline.Paths[path][method]
			if legacy.OperationID != current.OperationID {
				t.Errorf("%s %s changed operation ID %q to %q", method, path, legacy.OperationID, current.OperationID)
			}
			// FastAPI advertised a JSON document for a stream and a validation
			// response for path parsing. Check the actual Chi contracts explicitly.
			switch current.OperationID {
			case "reference-run_source_checks", "reference-check_source":
				content := current.Responses["200"].Content
				if len(content) != 1 || content["application/x-ndjson"] == nil {
					t.Fatalf("source checks must return NDJSON only: %v", content)
				}
				delete(legacy.Responses["200"].Content, "application/json")
			case "reference-cancel_running_load", "reference-update_source":
				if current.Responses["400"].Content["text/plain"] == nil {
					t.Errorf("%s missing malformed path response", path)
				}
				if current.OperationID == "reference-cancel_running_load" {
					if _, present := current.Responses["422"]; present {
						t.Error("cancel does not accept a request body")
					}
					delete(legacy.Responses, "422")
				}
			}
			for status, response := range legacy.Responses {
				for media := range response.Content {
					if _, present := current.Responses[status].Content[media]; !present {
						t.Errorf("%s %s lost %s response media type %s", method, path, status, media)
					}
				}
			}
		}
	}
}
