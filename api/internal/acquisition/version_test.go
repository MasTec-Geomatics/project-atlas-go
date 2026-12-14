package acquisition

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPVersionCheckUsesStrongValidator(t *testing.T) {
	for _, tc := range []struct {
		name, previous, tag, verdict string
		code                         int
	}{
		{"same", `"v1"`, `"v1"`, "unchanged", 200},
		{"different", `"v1"`, `"v2"`, "changed", 200},
		{"no baseline", "", `"v1"`, "unknown", 200},
		{"weak baseline", `W/"v1"`, `"v2"`, "unknown", 200},
		{"weak result", `"v1"`, `W/"v2"`, "unknown", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				if request.Method != http.MethodHead {
					t.Errorf("version check downloaded a body using %s", request.Method)
				}
				if tc.tag != "" {
					w.Header().Set("ETag", tc.tag)
				}
				w.WriteHeader(tc.code)
			}))
			defer server.Close()
			client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			observation, err := client.CheckVersion(context.Background(), server.URL, tc.previous)
			if err != nil || observation.Change != tc.verdict {
				t.Fatalf("%s got %+v, %v", tc.name, observation, err)
			}
		})
	}
}
