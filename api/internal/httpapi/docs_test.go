package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevelopmentDocs(t *testing.T) {
	for _, env := range []string{"", "production", "development"} {
		t.Setenv("APP_ENV", env)
		router := New("test", nil, CatalogAccess{})
		for _, path := range []string{"/docs", "/docs/app.js"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if env != "development" {
				if w.Code != 404 {
					t.Fatalf("docs served in %q", env)
				}
				continue
			}
			if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "connect-src 'self'") || strings.Contains(w.Body.String(), "https://") {
				t.Fatalf("unsafe or unavailable %s: %d", path, w.Code)
			}
			if path != "/docs" {
				for _, s := range []string{"/openapi.json", "operationId", "application/x-ndjson", "progress_done"} {
					if !strings.Contains(w.Body.String(), s) {
						t.Errorf("missing %s", s)
					}
				}
			}
		}
	}
}
