package acquisition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestWFSGMLVerifiesHitCount(t *testing.T) {
	for _, complete := range []bool{true, false} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query := r.URL.Query()
				if query.Get("typeName") != "mapunitpoly" || query.Get("bbox") == "" || query.Has("OUTPUTFORMAT") || query.Has("TYPENAME") || query.Get("keep") != "yes" {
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
			var downloaded int64
			client.Progress = func(done, _ int64) { downloaded = done }
			got, err := client.AcquireWFS(context.Background(), provider.URL+"?OUTPUTFORMAT=json&TYPENAME=other&keep=yes", WFSRequest{
				Version: "1.1.0", Layer: "mapunitpoly", BoundingBox: [4]float64{-100, 28, -99, 29}, MaxFeatures: 10,
			}, store)
			if complete {
				if downloaded == 0 || downloaded != got.Size {
					t.Fatalf("downloaded %d bytes, artifact contains %d", downloaded, got.Size)
				}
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

func TestWFSLimitsAndFailures(t *testing.T) {
	const root = `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" numberOfFeatures="0">`
	const end = `</wfs:FeatureCollection>`
	for _, suffix := range []string{"", end + "<extra/>", end + "trailing", strings.Repeat(" ", 1<<20) + end} {
		_, failure := wfsHits(t.Context(), strings.NewReader(root+suffix), 1)
		if failure == nil || failure.Kind != InvalidResponse {
			t.Errorf("malformed hits accepted: %v", failure)
		}
	}
	if _, failure := wfsHits(t.Context(), strings.NewReader(root+end), 1); failure == nil || failure.Kind != EmptyCoverage {
		t.Fatalf("empty hits: %v", failure)
	}
	if _, failure := wfsHits(t.Context(), iotest.ErrReader(os.ErrDeadlineExceeded), 1); failure == nil || failure.Kind != ResponseTimeout || !failure.Retryable {
		t.Errorf("hits timeout: %v", failure)
	}
	if err := verifyFeatureCollection(iotest.ErrReader(os.ErrDeadlineExceeded), 1); err == nil || classify(t.Context(), err).Kind != ResponseTimeout {
		t.Errorf("features timeout: %v", err)
	}
	chunk := "<attribute>" + strings.Repeat("x", 1<<20) + "</attribute>"
	if err := verifyFeatureCollection(strings.NewReader(root+strings.Repeat(chunk, 9)+end), 0); err != nil {
		t.Fatalf("ordinary collection exceeded per-token budget: %v", err)
	}
	enormous := strings.NewReader(root + strings.Repeat("x", 10<<20) + end)
	if err := verifyFeatureCollection(enormous, 0); err == nil || enormous.Len() == 0 {
		t.Errorf("unbounded token: %v", err)
	}
}

func TestWFSHitsRejectContradictoryCoverage(t *testing.T) {
	const document = `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs%s" xmlns:gml="http://www.opengis.net/gml" xmlns:vendor="urn:vendor" %s>%s</wfs:FeatureCollection>`
	for _, tc := range []struct {
		name, version, attrs, body string
		want                       int
		failure                    FailureKind
	}{
		{"empty", "", `numberOfFeatures="0"`, "", 0, EmptyCoverage},
		{"bounded", "", `numberOfFeatures="2"`, `<gml:boundedBy><gml:Null>missing</gml:Null></gml:boundedBy>`, 2, ""},
		{"matched", "/2.0", `numberMatched="2" numberReturned="0"`, "", 2, ""},
		{"empty members", "", `numberOfFeatures="0"`, `<gml:featureMembers/>`, 0, EmptyCoverage},
		{"vendor count", "", `vendor:numberOfFeatures="0"`, "", 0, InvalidResponse},
		{"member", "", `numberOfFeatures="0"`, `<gml:featureMember><record/></gml:featureMember>`, 0, InvalidResponse},
		{"members", "", `numberOfFeatures="0"`, `<gml:featureMembers><record/></gml:featureMembers>`, 0, InvalidResponse},
		{"unexpected data", "/2.0", `numberMatched="2"`, `<wfs:member><record/></wfs:member>`, 0, InvalidResponse},
		{"truncated", "/2.0", `numberMatched="0"`, `<wfs:truncatedResponse/>`, 0, InvalidResponse},
		{"exception", "", `numberOfFeatures="0"`, `<ServiceExceptionReport/>`, 0, InvalidResponse},
		{"returned", "/2.0", `numberMatched="0" numberReturned="1"`, "", 0, InvalidResponse},
		{"nested collection", "", `numberOfFeatures="0"`, `<wfs:FeatureCollection numberOfFeatures="1"/>`, 0, InvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(document, tc.version, tc.attrs, tc.body)
			count, failure := wfsHits(t.Context(), strings.NewReader(body), 2)
			if count != tc.want || (failure == nil) != (tc.failure == "") || failure != nil && failure.Kind != tc.failure {
				t.Fatalf("got %d, %v, want %d, %q", count, failure, tc.want, tc.failure)
			}
		})
	}
}

func TestWFSRetainsIdentityAcrossLongCommonPrefixes(t *testing.T) {
	const root = `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml">`
	const end = `</wfs:FeatureCollection>`
	prefix := strings.Repeat("x", 64<<10)
	member := func(suffix string) string {
		return `<gml:featureMember><record gml:id="` + prefix + suffix + `"/></gml:featureMember>`
	}
	if err := verifyFeatureCollection(strings.NewReader(root+member("a")+member("b")+end), 2); err != nil {
		t.Fatal(err)
	}
	if err := verifyFeatureCollection(strings.NewReader(root+member("a")+member("a")+end), 2); err == nil {
		t.Fatal("duplicate was accepted")
	}
}

func TestWFSCompletenessChecksFeatureResponse(t *testing.T) {
	for _, tc := range []struct {
		matched, returned, tail string
		valid                   bool
	}{
		{"2", "2", "", true},
		{"3", "2", "", false},
		{"2", "1", "", false},
		{"2", "2", "<wfs:truncatedResponse/>", false},
		{"unknown", "2", "", true},
		{"unknown", "1", "", false},
		{"2", "unknown", "", false},
	} {
		body := fmt.Sprintf(`<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs/2.0" numberMatched="%s" numberReturned="%s"><wfs:member><record fid="a"/></wfs:member><wfs:member><record fid="b"/></wfs:member>%s</wfs:FeatureCollection>`, tc.matched, tc.returned, tc.tail)
		err := verifyFeatureCollection(strings.NewReader(body), 2)
		if (err == nil) != tc.valid {
			t.Errorf("verification %+v: %v", tc, err)
		}
	}
}

func TestWFSShorthandGML3(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("outputFormat") != "GML3" || q.Get("bbox") != "-86.64,32.5,-86.639,32.501" {
			t.Errorf("unexpected WFS request: %v", q)
		}
		if q.Get("resultType") == "hits" {
			_, _ = fmt.Fprint(w, `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" numberOfFeatures="1"/>`)
			return
		}
		_, _ = fmt.Fprint(w, `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml"><gml:featureMember><record gml:id="a"/></gml:featureMember></wfs:FeatureCollection>`)
	}))
	defer provider.Close()
	store, err := artifact.New(t.TempDir(), 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
	_, err = client.AcquireWFS(t.Context(), provider.URL, WFSRequest{Version: "1.1.0", Layer: "mapunitpoly", BoundingBox: [4]float64{-86.64, 32.5, -86.639, 32.501}, MaxFeatures: 10, ShorthandBBox: true}, store)
	if err != nil {
		t.Fatal(err)
	}
}

func TestWFSSoilPolygonIdentity(t *testing.T) {
	const root = `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml" xmlns:ms="http://mapserver.gis.umn.edu/mapserver">`
	const end = `</wfs:FeatureCollection>`
	member := func(body string) string {
		return `<gml:featureMember><ms:mapunitpoly gml:id="mapunitpoly.128672">` + body + `</ms:mapunitpoly></gml:featureMember>`
	}
	key := func(n string) string { return "<ms:mupolygonkey>" + n + "</ms:mupolygonkey>" }
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{key("361136930"), true}, {key("361136931"), false}, {"", false}, {key("123") + key("234"), false}, {key("0"), false}, {key("abc"), false}, {key("00012"), false}, {"<mupolygonkey>124</mupolygonkey>", false},
	} {
		body := root + member(key("361136931")) + member(tc.body) + end
		if err := verifyWFSCollection(strings.NewReader(body), 2, true); (err == nil) != tc.ok {
			t.Errorf("polygon %q: %v", tc.body, err)
		}
		if err := verifyFeatureCollection(strings.NewReader(body), 2); err == nil {
			t.Fatal("ordinary WFS accepted duplicate GML IDs")
		}
	}
	if !SoilPolygons("https://SDMDataAccess.sc.egov.usda.gov/Spatial/SDMWGS84Geographic.wfs", "mapunitpoly") || SoilPolygons("https://example.org/Spatial/SDMWGS84Geographic.wfs", "mapunitpoly") || SoilPolygons("https://sdmdataaccess.sc.egov.usda.gov/Spatial/SDMWGS84Geographic.wfs", "other") {
		t.Fatal("wrong provider scope")
	}
}
