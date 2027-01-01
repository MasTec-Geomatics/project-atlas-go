package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestOGRTransformsKnownCRS(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required for the spatial integration test")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "projected.geojson")
	if err := os.WriteFile(input, []byte(`{
	  "type":"FeatureCollection",
	  "crs":{"type":"name","properties":{"name":"EPSG:3857"}},
	  "features":[{"type":"Feature","properties":{"fixture":"known"},
	    "geometry":{"type":"Point","coordinates":[1113194.9079327357,0]}}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var output bytes.Buffer
	if err := Transform(ctx, bin, input, "GeoJSON", "", 4096, &output); err != nil {
		t.Fatal(err)
	}

	if err := Transform(ctx, bin, input, "GeoJSON", "", 4096, fullDisk{}); !errors.Is(err, ErrTransform) {
		t.Fatalf("failed feature write must abort transformation, got %v", err)
	}
	if err := Transform(ctx, bin, input+".missing", "GeoJSON", "", 4096, &output); !errors.Is(err, os.ErrNotExist) || !errors.Is(err, ErrTransform) {
		t.Errorf("lost filesystem cause: %v", err)
	}
	var feature struct {
		Geometry struct {
			Coordinates []float64
		}
	}
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &feature); err != nil {
		t.Fatal(err)
	}
	if actual := feature.Geometry.Coordinates; len(actual) != 2 || math.Abs(actual[0]-10) > 0.000001 || actual[1] != 0 {
		t.Fatalf("unexpected transformed coordinates %v", actual)
	}
	if err := Transform(ctx, bin, input, "GeoJSON", "", 4, &output); !errors.Is(err, ErrTransformSize) {
		t.Fatalf("transform exceeding output limit returned %v", err)
	}
}

func TestOGRKeepsWFSIdentity(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr is required for the spatial integration test")
	}
	input := filepath.Join(t.TempDir(), "partition.gml")
	data := `<?xml version="1.0"?>
	<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml" xmlns:fixture="https://fixture.example.org">
	<gml:featureMember><fixture:places gml:id="places.42"><fixture:geometry><gml:Point srsName="EPSG:4326"><gml:pos>-97 31</gml:pos></gml:Point></fixture:geometry>
	<fixture:name>test</fixture:name></fixture:places></gml:featureMember>
	</wfs:FeatureCollection>`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var output bytes.Buffer
	if err := Transform(ctx, bin, input, "GML", "", 4096, &output); err != nil {
		t.Fatal(err)
	}
	row, keep, err := stageFeature(bytes.TrimSpace(output.Bytes()), StageOptions{PartitionScope: 1})
	if err != nil || !keep || !row.SourceFeatureID.Valid || row.SourceFeatureID.String != "places.42" {
		t.Fatalf("GDAL did not preserve the feature identity: %s %v", output.Bytes(), err)
	}
}

func TestOGRAuthorityAxisOrder(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	input := filepath.Join(t.TempDir(), "feature.gml")
	data := `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml" xmlns:ms="https://fixture.example.org">
 <gml:featureMember><ms:sample gml:id="site.1"><ms:point><gml:Point srsName="EPSG:4326"><gml:pos>32.5 -86.64</gml:pos></gml:Point></ms:point></ms:sample></gml:featureMember></wfs:FeatureCollection>`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := TransformGML(t.Context(), bin, input, 4096, &output, true, false); err != nil {
		t.Fatal(err)
	}
	var f struct {
		Geometry struct{ Coordinates [2]float64 }
	}
	if err := json.Unmarshal(output.Bytes(), &f); err != nil || f.Geometry.Coordinates != [2]float64{-86.64, 32.5} {
		t.Fatalf("incorrect coordinates %s %v", output.Bytes(), err)
	}
}

func TestTransformDiagnosticIsBoundedAndRedacted(t *testing.T) {
	var diagnostic gdalDiagnostic
	data := append([]byte("ERROR 4: provider details must not escape\n"), bytes.Repeat([]byte("x"), 8192)...)
	n, err := diagnostic.Write(data)
	if err != nil || n != len(data) || len(diagnostic) > 4096 || diagnostic.code() != " (ERROR 4)" {
		t.Fatalf("unsafe or incomplete diagnostic: %d bytes copied, %d retained, code %q, %v", n, len(diagnostic), diagnostic.code(), err)
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left") }
