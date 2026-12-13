package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestArcGISVerifiesAllObjectIDs(t *testing.T) {
	for _, outcome := range []string{"complete", "omitted", "late-error"} {
		t.Run(outcome, func(t *testing.T) {
			requests := []string{}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				query := r.Form
				if query.Get("where") != "STATE='TX'" {
					t.Error("source filter not applied to the provider query")
				}
				switch {
				case query.Get("returnCountOnly") == "true":
					_, _ = fmt.Fprint(w, `{"count":3}`)
				case query.Get("returnIdsOnly") == "true":
					_, _ = fmt.Fprint(w, `{"objectIdFieldName":"OBJECTID","objectIds":[30,10,20]}`)
				default:
					ids := query.Get("objectIds")
					requests = append(requests, ids)
					switch ids {
					case "10,20":
						_, _ = fmt.Fprint(w, `{"geometryType":"esriGeometryPoint","spatialReference":{"wkid":4326},"fields":[{"name":"OBJECTID","type":"esriFieldTypeOID"}],"features":[{"attributes":{"OBJECTID":10},"geometry":{"x":1,"y":2}},{"attributes":{"OBJECTID":20},"geometry":{"x":1,"y":2}}]}`)
					case "30":
						switch outcome {
						case "late-error":
							_, _ = fmt.Fprint(w, `{"error":{"code":503,"message":"sensitive upstream details"}}`)
						case "omitted":
							_, _ = fmt.Fprint(w, `{"geometryType":"esriGeometryPoint","spatialReference":{"wkid":4326},"fields":[{"name":"OBJECTID","type":"esriFieldTypeOID"}],"features":[]}`)
						default:
							_, _ = fmt.Fprint(w, `{"geometryType":"esriGeometryPoint","spatialReference":{"wkid":4326},"fields":[{"name":"OBJECTID","type":"esriFieldTypeOID"}],"features":[{"attributes":{"OBJECTID":30},"geometry":{"x":1,"y":2}}]}`)
						}
					default:
						t.Errorf("unexpected batch %q", ids)
					}
				}
			}))
			defer provider.Close()
			root := t.TempDir()
			store, err := artifact.New(root, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			httpClient := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			got, err := httpClient.AcquireArcGIS(context.Background(),
				provider.URL+"/query?where=STATE%3D%27TX%27", ArcGISPolicy{PageSize: 2, MaxFeatures: 10, MaxPageBytes: 4096}, store)
			if outcome != "complete" {
				var failure *Failure
				if !errors.As(err, &failure) || (failure.Kind != Incomplete && failure.Kind != ProviderFailure) {
					t.Fatalf("unexpected failure: %v", err)
				}
				files, err := filepath.Glob(filepath.Join(root, "*"))
				if err != nil || len(files) != 0 {
					t.Fatalf("partial artifact was persisted: %v %v", files, err)
				}
				return
			}
			if err != nil || got.Features != 3 || len(requests) != 2 {
				t.Fatalf("unexpected acquisition: %v err=%v batches=%v", got, err, requests)
			}
			body, err := store.OpenVerified(context.Background(), got.Artifact)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = body.Close() }()
			var features struct {
				Features []json.RawMessage `json:"features"`
			}
			if err := json.NewDecoder(body).Decode(&features); err != nil || len(features.Features) != 3 {
				t.Fatalf("unexpected artifact content: %v %v", features, err)
			}
		})
	}
}
