package pipeline

import (
	"encoding/json"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestFloodRepairPolicy(t *testing.T) {
	const endpoint = "https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/28/query?where=1%3D1&f=json"
	for _, tc := range []struct {
		name, url     string
		enabled, want bool
	}{
		{"explicit", endpoint, true, true},
		{"disabled", endpoint, false, false},
		{"different layer", "https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/29/query?f=json", true, false},
		{"different origin", "https://other.example.org/arcgis/rest/services/public/NFHL/MapServer/28/query?f=json", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := json.Marshal(registry.Config{Retrieval: registry.Retrieval{Adapter: registry.ArcGIS, Endpoint: tc.url, Format: "ESRIJSON"}})
			if err != nil {
				t.Fatal(err)
			}
			policy, err := json.Marshal(map[string]any{"allowed_hosts": []string{"hazards.fema.gov", "other.example.org"}, "fema_nfhl_make_valid": tc.enabled})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := json.Marshal(map[string]any{"sources": []execution.RevisionSnapshot{{Configuration: cfg, RequestPolicy: policy}}})
			if err != nil {
				t.Fatal(err)
			}
			planned, err := new(Pipeline).plan(t.Context(), execution.Run{Configuration: snapshot, State: "DC"})
			if err != nil || len(planned) != 1 || planned[0].makeValid != tc.want {
				t.Fatalf("plan = %+v, error = %v", planned, err)
			}
		})
	}
}
