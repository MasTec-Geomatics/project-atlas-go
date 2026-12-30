package pipeline

import (
	"encoding/json"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestMississippiPLSSRepairPolicy(t *testing.T) {
	const (
		base    = "https://gis.mississippi.edu/server/rest/services/Cadastral/"
		first   = base + "MS_PLSSFirstDivision_2018/MapServer/0/query?where=1%3D1&f=json"
		enabled = `{"allowed_hosts":["gis.mississippi.edu"],"ms_plss_first_division_make_valid":true}`
	)
	for _, tc := range []struct {
		name, state, url, policy string
		want                     bool
	}{
		{"first division", "MS", first, enabled, true},
		{"absent", "MS", first, `{"allowed_hosts":["gis.mississippi.edu"]}`, false},
		{"disabled", "MS", first, `{"allowed_hosts":["gis.mississippi.edu"],"ms_plss_first_division_make_valid":false}`, false},
		{"FEMA only", "MS", first, `{"allowed_hosts":["gis.mississippi.edu"],"fema_nfhl_make_valid":true}`, false},
		{"wrong state", "TX", first, enabled, false},
		{"second division", "MS", base + "MS_PLSSSecondDivision_2018/MapServer/0/query?f=json", enabled, false},
		{"townships", "MS", base + "MS_PLSSTownships_2018/MapServer/0/query?f=json", enabled, false},
		{"wrong layer", "MS", base + "MS_PLSSFirstDivision_2018/MapServer/1/query?f=json", enabled, false},
		{"other host", "MS", "https://other.example.org/server/rest/services/Cadastral/MS_PLSSFirstDivision_2018/MapServer/0/query?f=json", `{"allowed_hosts":["other.example.org"],"ms_plss_first_division_make_valid":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := json.Marshal(registry.Config{Retrieval: registry.Retrieval{Adapter: registry.ArcGIS, Endpoint: tc.url, Format: "ESRIJSON"}})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := json.Marshal(map[string]any{"sources": []execution.RevisionSnapshot{{Configuration: cfg, RequestPolicy: json.RawMessage(tc.policy)}}})
			if err != nil {
				t.Fatal(err)
			}
			planned, err := new(Pipeline).plan(t.Context(), execution.Run{Configuration: snapshot, State: tc.state})
			if err != nil || len(planned) != 1 || planned[0].makeValid != tc.want {
				t.Fatalf("plan = %+v, error = %v", planned, err)
			}
		})
	}
}
