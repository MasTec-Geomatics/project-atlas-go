package pipeline

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestArcGISRepairPolicy(t *testing.T) {
	const endpoint = "https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/28/query?where=1%3D1&f=json"
	const airspace = "https://services6.arcgis.com/ssFJjBXIUyZDrSYZ/arcgis/rest/services/Class_Airspace/FeatureServer/0/query?where=1%3D1&f=json"
	for _, tc := range []struct {
		name, url, key string
		enabled, want  bool
	}{
		{"class airspace", airspace, "faa_class_airspace_make_valid", true, true},
		{"airspace disabled", airspace, "faa_class_airspace_make_valid", false, false},
		{"wrong policy", airspace, "fema_nfhl_make_valid", true, false},
		{"other FAA service", "https://services6.arcgis.com/ssFJjBXIUyZDrSYZ/arcgis/rest/services/US_Airport/FeatureServer/0/query?f=json", "faa_class_airspace_make_valid", true, false},
		{"explicit", endpoint, "fema_nfhl_make_valid", true, true},
		{"disabled", endpoint, "fema_nfhl_make_valid", false, false},
		{"different layer", "https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/29/query?f=json", "fema_nfhl_make_valid", true, false},
		{"different origin", "https://other.example.org/arcgis/rest/services/public/NFHL/MapServer/28/query?f=json", "fema_nfhl_make_valid", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := json.Marshal(registry.Config{Retrieval: registry.Retrieval{Adapter: registry.ArcGIS, Endpoint: tc.url, Format: "ESRIJSON"}})
			if err != nil {
				t.Fatal(err)
			}
			policy, err := json.Marshal(map[string]any{"allowed_hosts": []string{"hazards.fema.gov", "other.example.org", "services6.arcgis.com"}, tc.key: tc.enabled})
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

func TestSolarCoverage(t *testing.T) {
	var all strings.Builder
	for _, st := range geography.States() {
		if st.Code != "ND" {
			fmt.Fprintf(&all, `{"properties":{"p_state":"%s"}}`, st.Code)
		}
	}
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{"absent", all.String(), true},
		{"present", all.String() + `{"properties":{"p_state":"ND"}}`, false},
		{"broken", all.String() + "{", false},
		{"missing", all.String() + "{}", false},
		{"partial", `{"properties":{"p_state":"MN"}}`, false},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := solarStateAbsent(t.Context(), strings.NewReader(tc.data), "ND"); got != tc.want {
				t.Errorf("absent = %v", got)
			}
		})
	}
}

func TestHabitatStagingLimit(t *testing.T) {
	const prefix = "https://services.arcgis.com/QVENGdaPbd4LUkLV/arcgis/rest/services/USFWS_Critical_Habitat/FeatureServer/"
	for _, tc := range []struct {
		url           string
		enabled, want bool
	}{
		{prefix + "0/query?f=json", true, true},
		{prefix + "2/query?f=json", true, true},
		{prefix + "2/query?f=json", false, false},
		{prefix + "20/query?f=json", true, false},
		{strings.Replace(prefix, "services.arcgis.com", "other.example.org", 1) + "2/query?f=json", true, false},
	} {
		cfg, err := json.Marshal(registry.Config{Retrieval: registry.Retrieval{Adapter: registry.ArcGIS, Endpoint: tc.url, Format: "ESRIJSON"}})
		if err != nil {
			t.Fatal(err)
		}
		policy, err := json.Marshal(map[string]any{"allowed_hosts": []string{"services.arcgis.com", "other.example.org"}, "usfws_habitat_large_features": tc.enabled})
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := json.Marshal(map[string]any{"sources": []execution.RevisionSnapshot{{Configuration: cfg, RequestPolicy: policy}}})
		if err != nil {
			t.Fatal(err)
		}
		planned, err := new(Pipeline).plan(t.Context(), execution.Run{Configuration: snapshot, State: "FL"})
		if err != nil || len(planned) != 1 || planned[0].largeFeatures != tc.want {
			t.Errorf("endpoint %s enabled %v: %+v %v", tc.url, tc.enabled, planned, err)
		}
	}
}

func TestArcGISEndpointPolicy(t *testing.T) {
	const endpoint = "https://services.arcgis.com/XG15cJAlne2vxtgt/arcgis/rest/services/National_Risk_Index_Census_Tracts/FeatureServer/0/query"
	for _, tc := range []struct {
		url           string
		repair, large bool
	}{
		{endpoint + "?where=1%3D1&f=json", true, false},
		{strings.Replace(endpoint, "/0/", "/1/", 1) + "?f=json", false, true},
		{strings.Replace(endpoint, "/0/", "/10/", 1) + "?f=json", false, false},
		{strings.Replace(endpoint, "services.arcgis.com", "other.example.org", 1) + "?f=json", false, false},
	} {
		cfg, err := json.Marshal(registry.Config{Retrieval: registry.Retrieval{Adapter: registry.ArcGIS, Endpoint: tc.url, Format: "ESRIJSON"}})
		if err != nil {
			t.Fatal(err)
		}
		policy, err := json.Marshal(map[string]any{"allowed_hosts": []string{"services.arcgis.com", "other.example.org"}, "arcgis_make_valid_endpoints": []string{endpoint}, "arcgis_large_feature_endpoints": []string{strings.Replace(endpoint, "/0/", "/1/", 1)}})
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := json.Marshal(map[string]any{"sources": []execution.RevisionSnapshot{{Configuration: cfg, RequestPolicy: policy}}})
		if err != nil {
			t.Fatal(err)
		}
		planned, err := new(Pipeline).plan(t.Context(), execution.Run{Configuration: snapshot, State: "MS"})
		if err != nil || len(planned) != 1 || planned[0].makeValid != tc.repair || planned[0].largeFeatures != tc.large {
			t.Errorf("policy mismatch for %s: %v", tc.url, err)
		}
	}
}

func TestSoilPolygonRepairPolicy(t *testing.T) {
	const endpoint = "https://sdmdataaccess.sc.egov.usda.gov/Spatial/SDMWGS84Geographic.wfs"
	for _, tc := range []struct {
		url, layer    string
		enabled, want bool
	}{
		{endpoint, "mapunitpoly", true, true},
		{endpoint, "mapunitpoly", false, false},
		{endpoint, "other", true, false},
		{"https://example.org/Spatial/SDMWGS84Geographic.wfs", "mapunitpoly", true, false},
	} {
		var p providerPolicy
		if tc.enabled {
			if err := json.Unmarshal([]byte(`{"soil_polygons_make_valid":true}`), &p); err != nil {
				t.Fatal(err)
			}
		}
		cfg := registry.Config{Retrieval: registry.Retrieval{Adapter: registry.WFS, Endpoint: tc.url, Layer: tc.layer}}
		if repair, large := p.geometryOptions(cfg); repair != tc.want || large {
			t.Errorf("unexpected soil policy for %+v", tc)
		}
	}
}
