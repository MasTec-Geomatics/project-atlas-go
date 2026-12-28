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

func TestArcGISPolygonRepair(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	path := filepath.Join(t.TempDir(), "flood.json")
	const input = `{"geometryType":"esriGeometryPolygon","spatialReference":{"wkid":4326},"fields":[{"name":"FLD_ZONE","type":"esriFieldTypeString"}],"features":[{"attributes":{"FLD_ZONE":"AE"},"geometry":{"rings":[[[0,0],[2,2],[2,0],[0,2],[0,0]]]}}]}`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := TransformArcGISValid(t.Context(), bin, path, 4096, &out, nil); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Geometry struct {
			Type        string
			Coordinates []json.RawMessage
		}
		Properties map[string]string
	}
	if err := json.Unmarshal(out.Bytes(), &row); err != nil || row.Geometry.Type != "MultiPolygon" || len(row.Geometry.Coordinates) != 2 || row.Properties["FLD_ZONE"] != "AE" {
		t.Fatalf("repair: %s (%v)", out.String(), err)
	}
	// A valid input should have identical output with and without repair.
	valid := strings.Replace(input, "[2,2],[2,0],[0,2]", "[0,2],[2,2],[2,0]", 1)
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	var normal bytes.Buffer
	if err := Transform(t.Context(), bin, path, "ESRIJSON", "", 4096, &normal); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := TransformArcGISValid(t.Context(), bin, path, 4096, &out, nil); err != nil || !bytes.Equal(normal.Bytes(), out.Bytes()) {
		t.Fatalf("valid geometry changed: %s vs %s (%v)", normal.String(), out.String(), err)
	}
	out.Reset()
	if err := TransformArcGISValid(t.Context(), bin, path, 10, &out, nil); !errors.Is(err, ErrTransformSize) {
		t.Fatalf("limit: %v", err)
	}
}
