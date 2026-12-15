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

func TestCountyDiscoveryPreservesFilters(t *testing.T) {
	cfg := registry.Config{
		Retrieval: registry.Retrieval{Adapter: registry.GoAnywhere, Format: "ESRI Shapefile", Endpoint: "https://data.example.org/{fips}/archive", ArchiveMember: "well{county}.zip", Layer: "well{county}s"},
		Keep:      map[string][]string{"county": {"{county}"}},
	}
	listing, err := cfg.ResolveInspection("TX")
	if err != nil || listing.ArchiveMember != "well{county}.zip" || listing.Endpoint != "https://data.example.org/48/archive" {
		t.Fatalf("discovery: %+v %v", listing, err)
	}
	for _, county := range []string{"001", "ABC"} {
		file, err := cfg.Resolve("TX", county)
		if err != nil || file.Layer != "well"+county+"s" || len(file.Keep["county"]) != 1 || file.Keep["county"][0] != county {
			t.Fatalf("county %s: %+v %v", county, file, err)
		}
	}
}
