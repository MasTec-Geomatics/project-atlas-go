package acquisition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestServiceSample(t *testing.T) {
	for _, tc := range []struct {
		name    string
		adapter registry.Adapter
		body    string
		fail    FailureKind
	}{
		{"arcgis", registry.ArcGIS, `{"geometryType":"esriGeometryPoint","spatialReference":{"wkid":4326},"fields":[{"name":"OBJECTID","type":"esriFieldTypeOID"}],"features":[{"attributes":{"OBJECTID":10},"geometry":{"x":1,"y":2}}],"exceededTransferLimit":true}`, ""},
		{"provider rejection", registry.ArcGIS, `{"error":{"code":403,"message":"secret"}}`, Authorization},
		{"ignored page size", registry.ArcGIS, `{"features":[{},{}]}`, InvalidResponse},
		{"oversize", registry.ArcGIS, strings.Repeat("x", 4097), Incomplete},
		{"wfs", registry.WFS, `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml"><gml:featureMember><record gml:id="a"/></gml:featureMember></wfs:FeatureCollection>`, ""},
		{"wfs exception", registry.WFS, `<ExceptionReport>secret</ExceptionReport>`, InvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}
				if tc.adapter == registry.ArcGIS {
					if r.Method != "POST" || r.Form.Get("resultRecordCount") != "1" || r.Form.Get("where") != "STATE='TX'" || r.Form.Get("outFields") != "*" || r.Form.Get("f") != "json" || r.Form.Has("orderByFields") {
						t.Errorf("bad service sample: %v", r.Form)
					}
				} else if r.Method != "GET" || r.Form.Get("typeName") != "hydro" || r.Form.Get("maxFeatures") != "1" || r.Form.Get("request") != "GetFeature" || r.Form.Has("OUTPUTFORMAT") {
					t.Errorf("bad WFS sample: %v", r.Form)
				}
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer provider.Close()
			store, err := artifact.New(t.TempDir(), 4096)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			var permits int
			client = client.WithPermit(func(context.Context) (func(time.Duration) error, error) {
				return func(time.Duration) error { permits++; return nil }, nil
			})
			cfg := registry.Retrieval{Adapter: tc.adapter, Endpoint: provider.URL + "/query?WHERE=STATE%3D%27TX%27&resultrecordcount=100&orderbyfields=OBJECTID"}
			if tc.adapter == registry.WFS {
				cfg.Endpoint = provider.URL + "/wfs?OUTPUTFORMAT=JSON&TYPENAME=bad"
				cfg.Layer = "hydro"
			}
			var done int64
			client.Progress = func(n, _ int64) { done = n }
			sample, err := client.AcquireSample(t.Context(), cfg, 4096, store)
			if permits != 1 {
				t.Fatalf("released %d permits", permits)
			}
			if tc.fail != "" {
				var failure *Failure
				if !errors.As(err, &failure) || failure.Kind != tc.fail || strings.Contains(err.Error(), "secret") {
					t.Fatalf("expected sanitized %s, got %v", tc.fail, err)
				}
				return
			}
			if err != nil || sample.Size == 0 || done != sample.Size {
				t.Fatalf("sample %v progress %d error %v", sample, done, err)
			}
		})
	}
}

func TestSampleRejectsChangedProviderAllowlist(t *testing.T) {
	client, err := NewHTTP([]string{"allowed.example.org"}, Policy{Attempts: 1, RequestTimeout: time.Second, InitialBackoff: time.Second, MaxBackoff: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client = client.WithPermit(func(context.Context) (func(time.Duration) error, error) {
		t.Fatal("acquired permit for rejected host")
		return nil, nil
	})
	store, err := artifact.New(t.TempDir(), 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, adapter := range []registry.Adapter{registry.DirectHTTP, registry.GoAnywhere, registry.ArcGIS, registry.WFS} {
		_, err := client.AcquireSample(t.Context(), registry.Retrieval{Adapter: adapter, Endpoint: "https://rejected.example.org/secret/query", ArchiveMember: "secret", Layer: "secret"}, 4096, store)
		var failure *Failure
		if !errors.As(err, &failure) || failure.Kind != ForbiddenDestination || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unexpected %s failure: %v", adapter, err)
		}
	}
}
