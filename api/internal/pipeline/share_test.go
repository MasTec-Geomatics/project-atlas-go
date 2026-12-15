package pipeline

import (
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestMissingCountyLayer(t *testing.T) {
	cfg := registry.Config{Retrieval: registry.Retrieval{Adapter: registry.GoAnywhere, Format: "ESRI Shapefile", Layer: "well001s"}}
	for _, tc := range []struct {
		names   []string
		missing bool
	}{
		{[]string{"well001b.shp", "well001b.shx", "well001b.dbf"}, true},
		{[]string{"nested/WELL001S.SHP", "well001b.shp"}, false},
		{[]string{"broken.shp"}, false},
		{[]string{"unrelated.txt"}, false},
		{[]string{"a/well001s.shp", "b/well001s.shp"}, false},
	} {
		if missingShareLayer(tc.names, cfg) != tc.missing {
			t.Errorf("incorrect missing layer classification %v", tc.names)
		}
	}
}
