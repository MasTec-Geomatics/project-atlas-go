package spatial

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func TestArcGISBatchTransform(t *testing.T) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	const header = `{"geometryType":"esriGeometryPoint","spatialReference":{"wkid":4326},"fields":[{"name":"Label","type":"esriFieldTypeString"}],"features":[`
	const row = `{"attributes":{"Label":"comma, bracket ]"},"geometry":{"x":1,"y":2}}`
	input := header + row + "," + strings.Replace(row, "comma, bracket ]", "second", 1) + "]}"
	var out bytes.Buffer
	run := func(raw string, limit int64, dst io.Writer) error {
		return transformArcGISBatches(t.Context(), bin, t.TempDir(), strings.NewReader(raw), int64(len(raw)), limit, dst, false, 1)
	}
	if err := run(input, 4096, &out); err != nil || bytes.Count(out.Bytes(), []byte("\n")) != 2 || !strings.Contains(out.String(), "comma, bracket ]") || !strings.Contains(out.String(), "second") {
		t.Fatalf("output %q: %v", out.String(), err)
	}
	if err := run(input, int64(out.Len()-1), io.Discard); !errors.Is(err, ErrTransformSize) {
		t.Fatalf("cumulative limit: %v", err)
	}
	for _, bad := range []string{input[:len(input)-2], input + "{}", header + row + ",null]}", header + row + `],"extra":0}`, header + "]}"} {
		if err := run(bad, 4096, io.Discard); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
