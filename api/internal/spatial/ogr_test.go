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
