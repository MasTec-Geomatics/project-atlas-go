package acquisition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestWFSGMLVerifiesHitCount(t *testing.T) {
	for _, complete := range []bool{true, false} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query := r.URL.Query()
				if query.Get("typeName") != "mapunitpoly" || query.Get("bbox") == "" {
					t.Errorf("unexpected WFS query: %v", query)
				}
				if query.Get("resultType") == "hits" {
					_, _ = fmt.Fprint(w, `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" numberOfFeatures="2"/>`)
					return
				}
				_, _ = fmt.Fprint(w, `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml">
					<gml:featureMember><record gml:id="a"/></gml:featureMember>`)
				if complete {
					_, _ = fmt.Fprint(w, `<gml:featureMember><record gml:id="b"/></gml:featureMember>`)
				}
				_, _ = fmt.Fprint(w, `</wfs:FeatureCollection>`)
			}))
			defer provider.Close()
			store, err := artifact.New(t.TempDir(), 4096)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			got, err := client.AcquireWFS(context.Background(), provider.URL, WFSRequest{
				Version: "1.1.0", Layer: "mapunitpoly", BoundingBox: [4]float64{-100, 28, -99, 29}, MaxFeatures: 10,
			}, store)
			if complete {
				if err != nil || got.Size < 50 {
					t.Fatalf("expected a verified GML artifact: %v %v", got, err)
				}
			} else {
				var failure *Failure
				if !errors.As(err, &failure) || failure.Kind != Incomplete {
					t.Fatalf("expected incomplete WFS error, got %v", err)
				}
			}
		})
	}
}
