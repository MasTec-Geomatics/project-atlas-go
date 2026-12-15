package spatial

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A narrow marsh separated by less than one centimeter has distinct
// vertices in the provider file. Rounding to seven decimals collapses it.
func TestOGRWetlandsRetainsNarrowPolygon(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "wetlands.geojson")
	if err := os.WriteFile(input, []byte(`{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"ATTRIBUTE":"PEM1C","WETLAND_TYPE":"Freshwater Emergent Wetland","ACRES":123456789.12345},"geometry":{"type":"Polygon","coordinates":[[[-97.0,31.0,1],[-96.99999997,31.0,2],[-96.99999997,31.001,3],[-97.0,31.001,4],[-97.0,31.0,1]]]}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	gpkg := filepath.Join(dir, "wetlands.gpkg")
	if data, err := exec.CommandContext(t.Context(), bin, "-f", "GPKG", gpkg, input, "-nln", "TX_Wetlands", "-dim", "XYZM").CombinedOutput(); err != nil {
		t.Fatalf("write fixture: %v %s", err, data)
	}
	var out bytes.Buffer
	if err := Transform(t.Context(), bin, gpkg, "GPKG", "TX_Wetlands", 4096, &out); err != nil {
		t.Fatal(err)
	}
	row, keep, err := stageFeature(out.Bytes(), StageOptions{Keep: map[string][]string{"WETLAND_TYPE": {"Freshwater Emergent Wetland"}}})
	if err != nil || !keep {
		t.Fatalf("stage fixture: %v, %s", err, out.Bytes())
	}
	var geom struct{ Coordinates [][][]float64 }
	if err := json.Unmarshal(row.Geometry, &geom); err != nil {
		t.Fatal(err)
	}
	if len(geom.Coordinates) != 1 || len(geom.Coordinates[0]) != 5 || len(geom.Coordinates[0][0]) != 2 || geom.Coordinates[0][0][0] == geom.Coordinates[0][1][0] {
		t.Fatalf("narrow XY footprint degraded: %s", row.Geometry)
	}
	if !strings.Contains(string(row.Attributes), `"acres":123456789.12345`) {
		t.Fatalf("lost decimal field: %s", row.Attributes)
	}
}

func TestStageProviderAttributesAndGeometry(t *testing.T) {
	const geom = `{"type":"Point","coordinates":[-97,31]}`
	for _, tc := range []struct {
		name, attributes, geometry string
		keep                       map[string][]string
		want                       error
	}{
		{"framework", `{"ID":"7","STATE":"Texas","geom":1,"ogc_fid":5,"acres":12345678901234567890.12345}`, geom, nil, nil},
		{"framework conflict", `{"ID":"7","source_id":1}`, geom, nil, ErrFieldConflict},
		{"case conflict", `{"Name":"7","NAME":"8"}`, geom, nil, ErrFieldConflict},
		{"missing filter", `{"NAME":"7"}`, geom, map[string][]string{"code": {"7"}}, ErrMissingField},
		{"nonspatial", `{}`, "null", nil, ErrMissingGeometry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, kept, err := stageFeature([]byte(`{"type":"Feature","properties":`+tc.attributes+`,"geometry":`+tc.geometry+"}"), StageOptions{Keep: tc.keep})
			if !errors.Is(err, tc.want) || kept != (tc.want == nil) {
				t.Fatalf("unexpected filter outcome: %t %v", kept, err)
			}
			if tc.want == nil && string(row.Attributes) != `{"acres":12345678901234567890.12345,"source_geom":1,"source_id":"7","source_state":"Texas"}` {
				t.Fatalf("unexpected provider fields: %s", row.Attributes)
			}
		})
	}
}

func TestOGRProjectedExtentPrefilter(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	input := filepath.Join(t.TempDir(), "projected.geojson")
	data := `{"type":"FeatureCollection","crs":{"type":"name","properties":{"name":"EPSG:3857"}},"features":[
 {"type":"Feature","properties":{"name":"outside"},"geometry":{"type":"Point","coordinates":[-1113194.90,0]}},
 {"type":"Feature","properties":{"name":"edge"},"geometry":{"type":"Point","coordinates":[0,0]}},
 {"type":"Feature","properties":{"name":"crossing"},"geometry":{"type":"LineString","coordinates":[[-1113194.90,0],[2226389.81,0]]}}
 ]}`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	extent := Extent{0, -1, 10, 1}
	if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 4096, &out, &extent, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "crossing") || !strings.Contains(out.String(), "edge") || strings.Contains(out.String(), "outside") {
		t.Fatalf("wrong selection %s", out.Bytes())
	}
	if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 16, &out, &extent, nil); !errors.Is(err, ErrTransformSize) {
		t.Fatalf("output limit bypassed: %v", err)
	}
	for _, bad := range []Extent{{1, 2, 1, 3}, {0, -91, 1, 2}, {99, 1, 98, 4}, {0, 0, 181, 80}} {
		if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 4096, &out, &bad, nil); !errors.Is(err, ErrMissingOutline) {
			t.Fatalf("invalid bounds %v: %v", bad, err)
		}
	}
}
