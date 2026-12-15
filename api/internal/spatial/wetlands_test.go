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

func TestOGRWetlandsExcludesOversizedRiverBeforeConversion(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "sample.geojson")
	gpkg := filepath.Join(dir, "sample.gpkg")
	// Use a small output budget to reproduce the effect of the excluded AR river.
	data := `{"type":"FeatureCollection","features":[
 {"type":"Feature","properties":{"WETLAND_TYPE":"Riverine","text":"` + strings.Repeat("x", 4096) + `"},"geometry":{"type":"Point","coordinates":[-92,34]}},
 {"type":"Feature","properties":{"WETLAND_TYPE":"Freshwater Forested/Shrub Wetland","text":"marsh"},"geometry":{"type":"Point","coordinates":[-92,34]}}]}`
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.CommandContext(t.Context(), bin, "-f", "GPKG", gpkg, input).Run(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field, value string
		layer        string
		want         error
	}{
		{"WETLAND_TYPE", "Freshwater Forested/Shrub Wetland", "sample", nil},
		{"WETLAND_TYPE", "Freshwater Forested/Shrub Wetland", "SAMPLE", nil},
		{"WETLAND_TYPE", "Riverine", "sample", ErrTransformSize},
		{"missing", "Riverine", "sample", ErrTransformSize},
		{"WETLAND_TYPE", "Riverine' OR 1=1 --", "sample", ErrTransformSize},
	} {
		var out bytes.Buffer
		keep := map[string][]string{tc.field: {tc.value}}
		err := TransformInExtent(t.Context(), bin, gpkg, "GPKG", tc.layer, 1024, &out, nil, keep)
		if !errors.Is(err, tc.want) {
			t.Errorf("filter %v: got %v, want %v", keep, err, tc.want)
		}
		if err == nil && (!strings.Contains(out.String(), "marsh") || strings.Contains(out.String(), "Riverine")) {
			t.Errorf("unexpected selection %s", out.String())
		}
	}
}

func TestOGRKeepEmbeddedNULForStaging(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	dir := t.TempDir()
	input, gpkg := filepath.Join(dir, "sample.geojson"), filepath.Join(dir, "sample.gpkg")
	if err := os.WriteFile(input, []byte(`{"type":"Feature","properties":{"kind":"marsh~suffix"},"geometry":{"type":"Point","coordinates":[-92,34]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.CommandContext(t.Context(), bin, "-f", "GPKG", gpkg, input).Run(); err != nil {
		t.Fatal(err)
	}
	// Preserve the SQLite record length while embedding a NUL in the text.
	data, err := os.ReadFile(gpkg)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte("marsh~suffix"), []byte("marsh\x00suffix"), 1)
	if err := os.WriteFile(gpkg, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := TransformInExtent(t.Context(), bin, gpkg, "GPKG", "sample", 4096, &out, nil, map[string][]string{"kind": {"marsh"}}); err != nil || out.Len() == 0 {
		t.Fatalf("ambiguous text did not reach staging: %v", err)
	}
}
