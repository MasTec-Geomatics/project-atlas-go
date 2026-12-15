package acquisition

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

// The soil map-unit service has returned successful hits responses without
// counts. A missing count is neither empty coverage nor a complete partition.
func TestWFSShorthandRequiresCount(t *testing.T) {
	for _, tc := range []struct {
		attribute string
		failure   FailureKind
	}{
		{"", InvalidResponse},
		{`numberMatched="unknown"`, Incomplete},
		{`numberOfFeatures="0"`, EmptyCoverage},
	} {
		t.Run(string(tc.failure), func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("resultType") != "hits" || q.Get("typeName") != "mapunitpoly" || q.Get("bbox") != "-100,28,-99,29" {
					t.Errorf("unexpected feature or count request: %v", q)
				}
				_, _ = fmt.Fprintf(w, `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" %s/>`, tc.attribute)
			}))
			defer provider.Close()
			store, err := artifact.New(t.TempDir(), 4096)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			got, err := client.AcquireWFS(t.Context(), provider.URL, WFSRequest{Version: "1.1.0", Layer: "mapunitpoly", BoundingBox: [4]float64{-100, 28, -99, 29}, MaxFeatures: 10, ShorthandBBox: true}, store)
			var failure *Failure
			if !errors.As(err, &failure) || failure.Kind != tc.failure || got.Size != 0 {
				t.Fatalf("response produced %+v and %v", got, err)
			}
		})
	}
}

// A complete-looking later page can repeat an earlier ID or change CRS.
// In both cases no partial download may survive the failed transfer.
func TestArcGISRejectsLaterPageDrift(t *testing.T) {
	for _, tc := range []struct {
		name     string
		id, wkid int
		failure  FailureKind
	}{
		{"repeat", 1, 4326, Incomplete},
		{"coordinate system", 3, 3857, InvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error(err)
					return
				}
				q := r.Form
				switch {
				case q.Get("returnCountOnly") == "true":
					_, _ = fmt.Fprint(w, `{"count":3}`)
				case q.Get("returnIdsOnly") == "true":
					_, _ = fmt.Fprint(w, `{"objectIdFieldName":"OBJECTID","objectIds":[1,2,3]}`)
				default:
					id, crs := q.Get("objectIds"), 4326
					if id == "3" {
						id, crs = fmt.Sprint(tc.id), tc.wkid
					}
					_, _ = fmt.Fprintf(w, `{"geometryType":"esriGeometryPoint","spatialReference":{"wkid":%d},"fields":[{"name":"OBJECTID","type":"esriFieldTypeOID"}],"features":[{"attributes":{"OBJECTID":%s},"geometry":{"x":-97,"y":30}}]}`, crs, id)
				}
			}))
			defer provider.Close()
			dir := t.TempDir()
			store, err := artifact.New(dir, 4096)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			_, err = client.AcquireArcGIS(t.Context(), provider.URL+"/query", ArcGISPolicy{PageSize: 1, MaxFeatures: 10, MaxPageBytes: 4096}, store)
			var failure *Failure
			if !errors.As(err, &failure) || failure.Kind != tc.failure {
				t.Fatalf("expected %s, got %v", tc.failure, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatalf("partial artifact: %v %v", files, err)
			}
		})
	}
}
