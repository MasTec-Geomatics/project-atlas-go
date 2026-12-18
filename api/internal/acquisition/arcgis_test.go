package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestArcGISVerifiesAllObjectIDs(t *testing.T) {
	for _, outcome := range []string{"complete", "omitted", "late-error"} {
		t.Run(outcome, func(t *testing.T) {
			requests := []string{}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				query := r.Form
				if query.Get("geometry") != "-100,25,-95,32" || query.Get("geometryType") != "esriGeometryEnvelope" || query.Get("inSR") != "4326" || query.Get("spatialRel") != "esriSpatialRelIntersects" {
					t.Errorf("missing state extent: %v", query)
				}
				if query.Has("resultrecordcount") || query.Has("orderbyfields") {
					t.Errorf("leaked pagination parameters: %v", query)
				}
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
			var downloaded int64
			httpClient.Progress = func(done, _ int64) { downloaded = done }
			got, err := httpClient.AcquireArcGIS(context.Background(),
				provider.URL+"/query?WHERE=STATE%3D%27TX%27&resultrecordcount=2&orderbyfields=OBJECTID", ArcGISPolicy{BoundingBox: &[4]float64{-100, 25, -95, 32}, PageSize: 2, MaxFeatures: 10, MaxPageBytes: 4096}, store)
			if outcome != "complete" {
				var failure *Failure
				if !errors.As(err, &failure) || (outcome == "omitted" && failure.Kind != Incomplete) || (outcome == "late-error" && (failure.Kind != ProviderFailure || failure.ProviderCode != 503)) {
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
			if downloaded == 0 || downloaded != got.Artifact.Size {
				t.Fatalf("downloaded %d bytes, artifact contains %d", downloaded, got.Artifact.Size)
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

func TestProviderCooldownUnderClientTimeout(t *testing.T) {
	for _, tc := range []struct {
		status   int
		envelope bool
		reject   bool
	}{
		{500, false, false}, {429, false, false}, {200, true, false}, {503, false, true}, {200, true, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "20")
			w.WriteHeader(tc.status)
			if tc.envelope {
				_, _ = fmt.Fprint(w, `{"error":{"code":503}}`)
			}
		}))
		client := server.Client()
		client.Timeout = time.Second
		var saved []time.Duration
		h := (&HTTP{client: client}).WithPermit(func(context.Context) (func(time.Duration) error, error) {
			return func(d time.Duration) error {
				saved = append(saved, d)
				if tc.reject {
					return &Failure{Kind: ProviderBudget}
				}
				return nil
			}, nil
		})
		endpoint, _ := url.Parse(server.URL)
		failure := h.arcGISRequestOnce(t.Context(), endpoint, nil, 1024, &struct{}{})
		server.Close()
		if len(saved) != 1 || saved[0] != 20*time.Second || failure == nil {
			t.Fatalf("status %d: saved %v, failure %v", tc.status, saved, failure)
		}
		if tc.reject && failure.Kind != ProviderBudget {
			t.Errorf("missed cooldown persistence failure: %v", failure)
		}
		if failure.RetryAfter != saved[0] {
			t.Errorf("local %s, shared %s", failure.RetryAfter, saved[0])
		}
	}
}

func TestRejectQuantizedCoordinates(t *testing.T) {
	var page arcGISPage
	if err := json.Unmarshal([]byte(`{"transform":{"scale":[1,1]},"geometryType":"esriGeometryPoint","spatialReference":{"wkid":4326},"fields":[{"name":"id"}],"features":[{"attributes":{"id":1}}]}`), &page); err != nil {
		t.Fatal(err)
	}
	if verifyArcGISPage(page, "id", []int64{1}) == nil {
		t.Fatal("accepted quantized coordinates without decoding")
	}
}

func TestArcGISZeroRequiresMatchingIDResponse(t *testing.T) {
	for _, index := range []string{
		`{"objectIdFieldName":"OBJECTID","objectIds":[]}`,
		`{"objectIdFieldName":"OBJECTID"}`,
		`{"objectIdFieldName":"OBJECTID","objectIds":null}`,
		`{"objectIdFieldName":"OBJECTID","objectIds":[10]}`,
		`{"objectIdFieldName":"OBJECTID","objectIds":[],"exceededTransferLimit":true}`,
	} {
		t.Run(index, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("returnCountOnly") == "true" {
					_, _ = fmt.Fprint(w, `{"count":0}`)
					return
				}
				if r.FormValue("returnIdsOnly") != "true" {
					t.Error("unexpected page request")
				}
				_, _ = fmt.Fprint(w, index)
			}))
			defer provider.Close()
			store, err := artifact.New(t.TempDir(), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			got, err := client.AcquireArcGIS(t.Context(), provider.URL+"/query", ArcGISPolicy{PageSize: 10, MaxFeatures: 10, MaxPageBytes: 4096}, store)
			if index == `{"objectIdFieldName":"OBJECTID","objectIds":[]}` {
				if err != nil || got.Features != 0 {
					t.Fatalf("expected verified zero: %v %v", got, err)
				}
			} else if f, ok := errors.AsType[*Failure](err); !ok || f.Detail != "arcgis_index_mismatch" {
				t.Errorf("unexpected index error: %v", err)
			}
		})
	}
}
