package spatial

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOGRNonlinearCRSKeepsInBoundsFeatures(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required")
	}
	input := filepath.Join(t.TempDir(), "albers.geojson")
	// Both points are in the state envelope. The southern point is just
	// inside 25 degrees north, between vertices of GDAL's projected mask.
	data := `{"type":"FeatureCollection","crs":{"type":"name","properties":{"name":"EPSG:5070"}},"features":[
 {"type":"Feature","properties":{"name":"southern"},"geometry":{"type":"Point","coordinates":[-12568.556683220735,218128.09616196263]}},
 {"type":"Feature","properties":{"name":"inside"},"geometry":{"type":"Point","coordinates":[0,769374.7267677679]}}
 ]}`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	extent := Extent{-106, 25, -93, 37}
	if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 4096, &out, &extent); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("southern")) || !bytes.Contains(out.Bytes(), []byte("inside")) {
		t.Fatalf("partial load after nonlinear projection: %s", out.Bytes())
	}
}

func TestExtentFilterRequiresUnambiguousCRS(t *testing.T) {
	const body = `{"driverShortName":"GPKG","layers":[{"name":"layer","featureCount":0,"geometryFields":[{"coordinateSystem":{"dataAxisToSRSAxisMapping":[2,1],"projjson":{"id":{"authority":"EPSG","code":4326}}}}]}]}`
	extent := Extent{-106, 25, -93, 37}
	if !axisAlignedCRS([]byte(body), "GPKG", "layer", extent) {
		t.Fatal("WGS84 filter unavailable")
	}
	for _, raw := range []string{
		"", `{"driverShortName":"GPKG","layers":[{"name":"layer","featureCount":0,"geometryFields":[{}]}]}`,
		strings.Replace(body, "4326", "5070", 1),
		strings.Replace(body, `"featureCount":0`, `"featureCount":1`, 1),
		strings.Replace(body, `"featureCount":0,`, "", 1),
		strings.Replace(body, `"featureCount":0`, `"featureCount":0,"fields":[{"name":"ogr_geometry"}]`, 1),
		strings.Replace(body, "EPSG", "CUSTOM", 1),
		strings.Replace(body, "[2,1]", "[1,2]", 1),
		strings.Replace(body, `"layer"`, `"other"`, 1),
		strings.Replace(body, `"layers":[`, `"layers":[{},`, 1),
		strings.Replace(body, `"geometryFields":[`, `"geometryFields":[{},`, 1),
	} {
		if axisAlignedCRS([]byte(raw), "GPKG", "layer", extent) {
			t.Fatalf("accepted ambiguous CRS %s", raw)
		}
	}
}

func TestOGRPrefilterPreservesMissingGeometryForValidation(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required")
	}
	input := filepath.Join(t.TempDir(), "null.geojson")
	data := `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"missing"},"geometry":null},{"type":"Feature","properties":{"name":"inside"},"geometry":{"type":"Point","coordinates":[-96,30]}}]}`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	extent := Extent{-106, 25, -93, 37}
	if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 4096, &out, &extent); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("missing")) {
		t.Fatal("null geometry was silently dropped before validation")
	}
}
