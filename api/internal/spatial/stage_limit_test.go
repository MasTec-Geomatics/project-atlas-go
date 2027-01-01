package spatial

import (
	"bufio"
	"errors"
	"io"
	"testing"
)

func TestStageFeatureLimit(t *testing.T) {
	for _, tc := range []struct {
		large bool
		size  int
		want  bool
	}{
		{false, (16 << 20) - 1, true}, {false, 16 << 20, false}, {true, 57460637, true}, {true, 64 << 20, false},
	} {
		line := featureScanner(io.LimitReader(repeatedByte{}, int64(tc.size)), tc.large)
		if got := line.Scan(); got != tc.want || (!got && !errors.Is(line.Err(), bufio.ErrTooLong)) {
			t.Fatalf("size=%d large=%v accepted=%v err=%v", tc.size, tc.large, got, line.Err())
		}
	}
}

type repeatedByte struct{}

func (repeatedByte) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestSoilPolygonStagingKey(t *testing.T) {
	data := []byte(`{"type":"Feature","properties":{"gml_id":"mapunitpoly.128672","mupolygonkey":361136930},"geometry":{"type":"Point","coordinates":[-77,39]}}`)
	for _, soil := range []bool{true, false} {
		r, ok, err := stageFeature(data, StageOptions{PartitionScope: 1, SoilPolygons: soil})
		want := "mapunitpoly.128672"
		if soil {
			want = "361136930"
		}
		if err != nil || !ok || r.SourceFeatureID.String != want {
			t.Fatalf("expected %s got %v %v", want, r.SourceFeatureID, err)
		}
	}
}
