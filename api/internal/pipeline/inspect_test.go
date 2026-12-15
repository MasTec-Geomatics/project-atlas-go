package pipeline

import (
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestResolveInspection(t *testing.T) {
	for _, tc := range []struct {
		name         string
		adapter      registry.Adapter
		member, want string
		reject       bool
	}{
		{"auto file", registry.DirectHTTP, "", "", false},
		{"named file", registry.DirectHTTP, "roads_{state}.shp", "roads_TX.shp", false},
		{"share", registry.GoAnywhere, "{fips}_{state}_{county}.zip", "48_TX_{county}.zip", false},
		{"exact share", registry.GoAnywhere, "{state}", "TX", false},
		{"missing member", registry.GoAnywhere, "", "", true},
		{"traversal", registry.GoAnywhere, "../county.zip", "", true},
		{"unknown placeholder", registry.GoAnywhere, "{country}.zip", "", true},
		{"ambiguous county", registry.GoAnywhere, "{county}{county}.zip", "", true},
		{"illegal county", registry.DirectHTTP, "{county}.shp", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := registry.Config{Retrieval: registry.Retrieval{Adapter: tc.adapter, Endpoint: "https://data.example.org/{fips}/archive", ArchiveMember: tc.member}}
			if _, err := config.ResolveInspection("XX"); err == nil {
				t.Fatal("invalid state accepted")
			}
			resolved, err := config.ResolveInspection("TX")
			if (err != nil) != tc.reject {
				t.Fatalf("unexpected resolution error: %v", err)
			}
			if !tc.reject && (resolved.Format != "" || resolved.ArchiveMember != tc.want || resolved.Endpoint != "https://data.example.org/48/archive") {
				t.Fatalf("unexpected configuration: %+v", resolved)
			}
		})
	}
}
