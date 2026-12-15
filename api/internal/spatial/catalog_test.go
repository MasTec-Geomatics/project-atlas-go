package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Seed 38 filters the OSM lines layer by power. A field buried only in
// other_tags would be invisible to both the source editor and the filter.
func TestOGROSMPowerFields(t *testing.T) {
	const data = `<osm version="0.6" generator="atlas">
 <node id="1" lat="30.0" lon="-97.0"/>
 <node id="2" lat="30.1" lon="-97.1"/>
 <way id="10"><nd ref="1"/><nd ref="2"/><tag k="power" v="line"/><tag k="voltage" v="138000"/></way>
 <way id="11"><nd ref="2"/><nd ref="1"/><tag k="power" v="minor_line"/></way>
 </osm>`
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	info, err := inspectFixture(t, ctx, infoBinary(t), []byte(data), "", "", nil)
	if err != nil || info.Format != "OSM" {
		t.Fatalf("inspection failed: %+v %v", info, err)
	}
	found := false
	for _, layer := range info.Layers {
		if layer.Name == "lines" {
			found = slices.Contains(layer.Fields, "power") && slices.Contains(layer.Fields, "voltage")
		}
	}
	if !found {
		t.Fatalf("missing power fields: %+v", info.Layers)
	}
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "transmission.osm")
	if err := os.WriteFile(input, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var seq bytes.Buffer
	if err := Transform(ctx, bin, input, "OSM", "lines", 8192, &seq); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(seq.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("wanted two power ways: %s", seq.Bytes())
	}
	kept := 0
	for _, line := range lines {
		row, keep, err := stageFeature(line, StageOptions{Keep: map[string][]string{"power": {"line"}}})
		if err != nil {
			t.Fatal(err)
		}
		if !keep {
			continue
		}
		kept++
		var tags map[string]any
		if err := json.Unmarshal(row.Attributes, &tags); err != nil || tags["power"] != "line" || tags["voltage"] != "138000" {
			t.Fatalf("power attributes %s: %v", row.Attributes, err)
		}
	}
	if kept != 1 {
		t.Fatalf("wanted exactly one transmission line, got %d", kept)
	}
}
