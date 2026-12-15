package spatial

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/inspection"
)

const inspectGeoJSON = `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"Kind":"lake","ACRES":42},"geometry":{"type":"Point","coordinates":[-97,31]}}]}`

func inspectFixture(t *testing.T, ctx context.Context, binary string, data []byte, hint, member string, report inspection.Progress) (inspection.Result, error) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "artifact-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	return Inspect(ctx, binary, t.TempDir(), file, int64(len(data)), hint, member, ZipLimits{Entries: 10, Bytes: 4 << 20}, report)
}

func infoBinary(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("ogrinfo")
	if err != nil {
		t.Skip("ogrinfo is required for metadata inspection")
	}
	return bin
}

func TestOGRInspectLocalFormats(t *testing.T) {
	bin := infoBinary(t)
	for _, tc := range []struct{ hint, data, format, layer, field string }{
		{"", inspectGeoJSON, "GeoJSON", "input", "ACRES"},
		{"", `<osm version="0.6" generator="atlas"><node id="1" lat="31" lon="-97"/></osm>`, "OSM", "lines", "power"},
		{"ESRIJSON", `{"geometryType":"esriGeometryPoint","fields":[{"name":"Site","type":"esriFieldTypeString"}],"features":[{"attributes":{"Site":"x"},"geometry":{"x":-97,"y":31}}]}`, "ESRIJSON", "", "Site"},
		{"GML", `<wfs:FeatureCollection xmlns:wfs="http://www.opengis.net/wfs" xmlns:gml="http://www.opengis.net/gml" xmlns:test="https://fixture.example.org"><gml:featureMember><test:places gml:id="p.1"><test:name>Here</test:name></test:places></gml:featureMember></wfs:FeatureCollection>`, "WFS", "places", "name"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			result, err := inspectFixture(t, t.Context(), bin, []byte(tc.data), tc.hint, "", nil)
			if err != nil || result.Format != tc.format {
				t.Fatalf("inspection: %+v, %v", result, err)
			}
			for _, layer := range result.Layers {
				if (tc.layer == "" || layer.Name == tc.layer) && slices.Contains(layer.Fields, tc.field) {
					return
				}
			}
			t.Fatalf("missing %s field in %+v", tc.field, result)
		})
	}
}

func TestOGRInspectArchiveLayers(t *testing.T) {
	bin := infoBinary(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "source.geojson")
	dataset := filepath.Join(dir, "wetlands.gpkg")
	if err := os.WriteFile(source, []byte(inspectGeoJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	var layers []inspection.Layer
	for _, layer := range []string{"TX_Wetlands", "US_Wetlands"} {
		cmd := exec.CommandContext(t.Context(), "ogr2ogr", "-append", "-f", "GPKG", "-nln", layer, dataset, source)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build GeoPackage: %s %v", out, err)
		}
		layers = append(layers, inspection.Layer{Name: layer, Fields: []string{"Kind", "ACRES"}})
	}
	data, err := os.ReadFile(dataset)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, name := range []string{"nested/a.gpkg", "nested/b.gpkg"} {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = member.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectFixture(t, t.Context(), bin, buf.Bytes(), "", "", nil); !errors.Is(err, ErrDatasetSelection) {
		t.Fatalf("ambiguous selection: %v", err)
	}
	var unzipped, reading bool
	report := func(stage string, done, total int64) {
		if stage == "unzipping" && done == total && done == int64(len(data)*2) {
			unzipped = true
		}
		if stage == "reading" && unzipped && done == -1 && total == -1 {
			reading = true
		}
	}
	got, err := inspectFixture(t, t.Context(), bin, buf.Bytes(), "", "a.gpkg", report)
	if err != nil || got.Format != "GPKG" || !reflect.DeepEqual(got.Layers, layers) || !reading {
		t.Fatalf("layers %+v, reading=%v: %v", got, reading, err)
	}
}

func TestOGRInspectRejectsBadData(t *testing.T) {
	bin := infoBinary(t)
	for _, tc := range []struct{ hint, body string }{
		{"", "PK invalid"},
		{"", "invalid"},
		{"VRT", inspectGeoJSON},
		{"", `<OGRVRTDataSource><OGRVRTLayer name="untrusted"><SrcDataSource>other.geojson</SrcDataSource></OGRVRTLayer></OGRVRTDataSource>`},
	} {
		if _, err := inspectFixture(t, t.Context(), bin, []byte(tc.body), tc.hint, "", nil); err == nil {
			t.Errorf("unexpected success for %q", tc)
		}
	}
}

func TestInspectCancellationAndBounds(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "slow")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec sleep 5\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := inspectFixture(t, ctx, binary, []byte(inspectGeoJSON), "", "", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if _, err := inspectFixture(t, ctx, binary, []byte(inspectGeoJSON), "", "", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec head -c 4194304 /dev/zero\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectFixture(t, t.Context(), binary, []byte(inspectGeoJSON), "", "", nil); !errors.Is(err, ErrTransformSize) {
		t.Fatalf("output limit: %v", err)
	}
}

func TestInspectMetadataValidation(t *testing.T) {
	for _, body := range []string{
		`{"driverShortName":"VRT","layers":[{"name":"wrong"}]}`,
		`{"driverShortName":"GPKG","layers":[]}`,
		`{"driverShortName":"GPKG","layers":[{"name":"-sql"}]}`,
		`{"driverShortName":"GPKG","layers":[{"name":"valid","fields":[{"name":"a\nb"}]}]}`,
		`{"driverShortName":"GPKG","layers":[{"name":"valid","fields":[{"name":"` + string(bytes.Repeat([]byte{'a'}, 513)) + `"}]}]}`,
		`{"driverShortName":"GPKG","layers":[{"name":"valid"},{"name":" "}]}`,
	} {
		if result, err := decodeMetadata([]byte(body), "GPKG"); !errors.Is(err, ErrTransform) || len(result.Layers) > 0 {
			t.Fatalf("accepted invalid metadata: %+v %v", result, err)
		}
	}
	result, err := decodeMetadata([]byte(`{"driverShortName":"GPKG","layers":[{"name":"no_fields"}]}`), "GPKG")
	if err != nil || len(result.Layers) != 1 || result.Layers[0].Fields == nil {
		t.Fatalf("unexpected empty fields: %+v %v", result, err)
	}
}

func TestInspectArchiveFormats(t *testing.T) {
	names := []string{"nested/data.gdb/a.gdbtable", "nested/data.gdb/b.gdbtable", "folder/roads.SHP", "data.pbf", "config.vrt"}
	for _, tc := range []struct{ hint, member, dataset, format string }{
		{"", "", "folder/roads.SHP", "ESRI Shapefile"},
		{"OpenFileGDB", "", "nested/data.gdb", "OpenFileGDB"},
		{"", "data.pbf", "data.pbf", "OSM"},
		{"VRT", "config.vrt", "", ""},
		{"", "missing", "", ""},
	} {
		got, format, err := inspectMember(names, tc.hint, tc.member)
		if (err == nil) != (tc.dataset != "") || got != tc.dataset || format != tc.format {
			t.Errorf("inspection %q: %q %q %v", tc, got, format, err)
		}
	}
}

func TestOGRInspectCountyShapefiles(t *testing.T) {
	bin := infoBinary(t)
	dir := t.TempDir()
	source := filepath.Join(t.TempDir(), "wells.geojson")
	if err := os.WriteFile(source, []byte(inspectGeoJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, layer := range []string{"well001b", "well001s"} {
		cmd := exec.CommandContext(t.Context(), "ogr2ogr", "-f", "ESRI Shapefile", filepath.Join(dir, layer+".shp"), source)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build county fixture: %s %v", out, err)
		}
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	if err := writer.AddFS(os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		member string
		names  []string
	}{
		{"", []string{"well001b", "well001s"}},
		{"well001s.shp", []string{"well001s"}},
	} {
		got, err := inspectFixture(t, t.Context(), bin, buf.Bytes(), "", tc.member, nil)
		if err != nil || got.Format != "ESRI Shapefile" {
			t.Fatalf("county inspection: %+v, %v", got, err)
		}
		var names []string
		for _, layer := range got.Layers {
			names = append(names, layer.Name)
			if !slices.Equal(layer.Fields, []string{"Kind", "ACRES"}) {
				t.Fatalf("fields: %+v", layer)
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, tc.names) {
			t.Fatalf("got %q want %q", names, tc.names)
		}
	}
	if _, _, err := inspectMember([]string{"one/well001b.shp", "two/well001s.shp"}, "", ""); !errors.Is(err, ErrDatasetSelection) {
		t.Fatalf("different directories: %v", err)
	}
}
