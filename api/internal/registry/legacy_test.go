package registry

import (
	"strings"
	"testing"
)

func TestLegacyConversionPreservesBehavior(t *testing.T) {
	state := "TX"
	old := LegacySource{
		ID: 418, Layer: "hydro.well_reports", State: &state,
		URL:        "https://data.example.org/FeatureServer/0/query?orderByFields=OBJECTID&resultRecordCount=100&where=ST%3D%27{state}%27",
		AccessType: "service", Format: "ESRIJSON", ClipToState: true, Heavy: true,
		Keep: map[string][]string{"STATEFP": {"{fips}"}},
	}
	entry, err := old.prepare()
	if err != nil {
		t.Fatal(err)
	}
	if entry.config.Adapter != ArcGIS || entry.config.PageSize != 100 || entry.config.SortField != "OBJECTID" ||
		!entry.config.Heavy || entry.source.Enabled || entry.host != "data.example.org" ||
		entry.schema != "hydro" || entry.table != "well_reports" || entry.config.Keep["STATEFP"][0] != "{fips}" {
		t.Fatalf("lost source configuration on conversion: %+v", entry)
	}
}

func TestInvalidLegacyRowsBlockAnEntireImport(t *testing.T) {
	records := []LegacySource{
		{ID: 1, Layer: "hydro.flood", URL: "https://data.example.org/a", AccessType: "file", Format: "GPKG"},
		{ID: 2, Layer: "public.sources", URL: "https://data.example.org/b", AccessType: "file", Format: "GPKG"},
	}
	if err := ValidateLegacy(records); err == nil {
		t.Fatal("catalog with reserved schema was accepted")
	}
}

func TestSourceLayerNamesReserveRoomForStateViews(t *testing.T) {
	for _, tc := range []struct {
		table string
		valid bool
	}{
		{"a", true},
		{strings.Repeat("a", 60), true},
		{strings.Repeat("a", 61), false},
		{strings.Repeat("a", 63), false},
		{"_invalid", false},
		{"Upper", false},
		{"a.b", false},
	} {
		source := LegacySource{ID: 1, Layer: "hydro." + tc.table, URL: "https://data.example.org/a", AccessType: "file", Format: "GPKG"}
		if _, err := FromCompatible(source); (err == nil) != tc.valid {
			t.Errorf("source %q: %v", source.Layer, err)
		}
		if err := ValidateLegacy([]LegacySource{source}); (err == nil) != tc.valid {
			t.Errorf("import %q: %v", source.Layer, err)
		}
	}
}

func TestLegacyIDAndStateViewReservations(t *testing.T) {
	a := LegacySource{ID: 1 << 40, Layer: "hydro.parcels", URL: "https://data.example.org/data", AccessType: "file", Format: "GPKG"}
	if ValidateLegacy([]LegacySource{a}) == nil {
		t.Fatal("accepted generated source ID")
	}
	a.ID--
	b := a
	b.ID = 2
	for _, tc := range []struct {
		layer string
		valid bool
	}{
		{"hydro.parcels_tx", false}, {"hydro.parcels_dc", false}, {"hydro.parcels_zz", true}, {"land.parcels_tx", true}, {"hydro.parcels", true},
	} {
		b.Layer = tc.layer
		for _, sources := range [][]LegacySource{{a, b}, {b, a}} {
			if err := ValidateLegacy(sources); (err == nil) != tc.valid {
				t.Errorf("unexpected validation for %s: %v", b.Layer, err)
			}
		}
	}
}

func TestArcGISQueryParametersAreCaseInsensitive(t *testing.T) {
	base := "https://data.example.org/FeatureServer/0/query?"
	source := LegacySource{ID: 1, Layer: "hydro.parcels", URL: base + "resultrecordcount=50&orderbyfields=OBJECTID", Format: "ESRIJSON", AccessType: "service"}
	c, err := FromCompatible(source)
	if err != nil || c.PageSize != 50 || c.SortField != "OBJECTID" {
		t.Errorf("pagination: %+v %v", c, err)
	}
	for _, query := range []string{"objectIds=10,20", "quantizationParameters=bad", "where=x&WHERE=y"} {
		source.URL = base + query
		if _, err := FromCompatible(source); err == nil {
			t.Errorf("accepted %s", query)
		}
	}
}
