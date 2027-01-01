package spatial

import (
	"bytes"
	"errors"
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
	if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 4096, &out, &extent, nil); err != nil {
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
	if err := TransformInExtent(t.Context(), bin, input, "GeoJSON", "", 4096, &out, &extent, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("missing")) {
		t.Fatal("null geometry was silently dropped before validation")
	}
}

func TestOGRGeoPackageFilterAndEmptyGeometry(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required")
	}
	dir := t.TempDir()
	extent := Extent{-106, 25, -93, 37}
	for _, tc := range []struct{ column, extra string }{
		{"geom", ""},
		{"SHAPE", ""},
		{"geom", `,{"type":"Feature","properties":{"name":"missing"},"geometry":null}`},
		{"geom", `,{"type":"Feature","properties":{"name":"missing"},"geometry":{"type":"Polygon","coordinates":[]}}`},
		{"geom", `,{"type":"Feature","properties":{"name":"missing"},"geometry":{"type":"GeometryCollection","geometries":[{"type":"Polygon","coordinates":[]}]}}`},
	} {
		input := filepath.Join(dir, "source.geojson")
		data := `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"inside"},"geometry":{"type":"Polygon","coordinates":[[[-95,31],[-96,31],[-96,30],[-95,31]]]}},{"type":"Feature","properties":{"name":"outside"},"geometry":{"type":"Polygon","coordinates":[[[10,31],[11,31],[11,30],[10,31]]]}}` + tc.extra + `]}`
		if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		gpkg := filepath.Join(t.TempDir(), "source.gpkg")
		if err := exec.CommandContext(t.Context(), bin, "-f", "GPKG", "-lco", "GEOMETRY_NAME="+tc.column, gpkg, input).Run(); err != nil {
			t.Fatal(err)
		}
		for _, source := range []struct{ path, driver string }{{input, "GeoJSON"}, {gpkg, "GPKG"}} {
			var out bytes.Buffer
			if err := TransformInExtent(t.Context(), bin, source.path, source.driver, "source", 4096, &out, &extent, nil); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "inside") || tc.extra == "" && strings.Contains(out.String(), "outside") || tc.extra != "" && !strings.Contains(out.String(), "missing") {
				t.Errorf("%s %s extra %q: %s", source.driver, tc.column, tc.extra, out.String())
			}
		}
	}
}

func TestOGRShapefileEmptyEnvelopeRechecksSource(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "input.geojson")
	dataset := filepath.Join(dir, "faults.shp")
	data := `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"west"},"geometry":{"type":"Point","coordinates":[-119,36]}},{"type":"Feature","properties":{"name":"east"},"geometry":{"type":"Point","coordinates":[-80,38]}}]}`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), bin, "-f", "ESRI Shapefile", dataset, input).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	extent := Extent{-106, 25, -93, 37}
	var out bytes.Buffer
	transform := func(limit int64) error {
		out.Reset()
		return TransformInExtent(t.Context(), bin, dataset, "ESRI Shapefile", "faults", limit, &out, &extent, nil)
	}
	if err := transform(4096); err != nil || !strings.Contains(out.String(), "west") || !strings.Contains(out.String(), "east") {
		t.Fatalf("empty prefilter lost source evidence: %v %s", err, out.String())
	}
	if err := transform(10); !errors.Is(err, ErrTransformSize) {
		t.Fatalf("fallback lost byte limit: %v", err)
	}
	extent = Extent{-120, 35, -118, 37}
	if err := transform(4096); err != nil || !strings.Contains(out.String(), "west") || strings.Contains(out.String(), "east") {
		t.Fatalf("nonempty filter: %v %s", err, out.String())
	}
}
