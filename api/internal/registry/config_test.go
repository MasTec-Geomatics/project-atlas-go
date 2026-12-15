package registry

import (
	"testing"
)

func TestTemplatesAndRetrievalFingerprint(t *testing.T) {
	config := Config{
		Retrieval: Retrieval{
			Adapter: GoAnywhere, Endpoint: "https://files.example.org/{state}/{fips}",
			Format: "ESRI Shapefile", ArchiveMember: "pipeline{county}.zip", Layer: "pipe{county}l",
		},
		Keep:    map[string][]string{"STATEFP": {"{fips}"}},
		License: "CC0",
	}
	resolved, err := config.Resolve("TX", "201")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Endpoint != "https://files.example.org/TX/48" ||
		resolved.ArchiveMember != "pipeline201.zip" || resolved.Layer != "pipe201l" ||
		resolved.Keep["STATEFP"][0] != "48" || config.Keep["STATEFP"][0] != "{fips}" {
		t.Fatalf("unexpected resolution %#v", resolved)
	}
	fingerprint, err := config.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	config.License = "Public domain"
	config.Attribution = "Example Provider"
	got, err := config.Fingerprint()
	if err != nil || fingerprint != got {
		t.Fatalf("license-only revision changed retrieval equivalence: %v", err)
	}
	config.Keep["STATEFP"] = []string{"12"}
	got, err = config.Fingerprint()
	if err != nil || fingerprint == got {
		t.Fatalf("filtered retrieval retained old fingerprint: %v", err)
	}
}

func TestConfigurationRejectsAmbiguousOrUnsafeInputs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		retrieval Retrieval
	}{
		{"hostname template", Retrieval{Adapter: DirectHTTP, Format: "GPKG", Endpoint: "https://{state}.example.org/file"}},
		{"unknown template", Retrieval{Adapter: DirectHTTP, Format: "GPKG", Endpoint: "https://data.example.org/{password}"}},
		{"unsupported county", Retrieval{Adapter: DirectHTTP, Format: "GPKG", Endpoint: "https://data.example.org/{county}.gpkg"}},
		{"missing query path", Retrieval{Adapter: ArcGIS, Format: "ESRIJSON", Endpoint: "https://data.example.org/FeatureServer/0"}},
		{"URL credentials", Retrieval{Adapter: DirectHTTP, Format: "GPKG", Endpoint: "https://someone:secret@data.example.org/file"}},
		{"query credentials", Retrieval{Adapter: ArcGIS, Format: "ESRIJSON", Endpoint: "https://data.example.org/0/query?token=secret"}},
		{"member traversal", Retrieval{Adapter: GoAnywhere, Format: "GPKG", Endpoint: "https://data.example.org", ArchiveMember: "../{county}.zip"}},
		{"uncounted pages", Retrieval{Adapter: ArcGIS, Format: "ESRIJSON", Endpoint: "https://data.example.org/0/query", PageSize: 100}},
		{"mismatched driver", Retrieval{Adapter: WFS, Format: "ESRIJSON", Endpoint: "https://data.example.org", Layer: "mapunits"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := (Config{Retrieval: tc.retrieval}).Validate(); err == nil {
				t.Fatal("invalid configuration was accepted")
			}
		})
	}
}

func TestCountyFilterExpansion(t *testing.T) {
	c := Config{Retrieval: Retrieval{Endpoint: "https://data.example.org/data", Format: "GPKG", Adapter: DirectHTTP}, Keep: map[string][]string{"county": {"{county}"}}}
	if c.Validate() == nil {
		t.Fatal("filter requires county expansion")
	}
	c.Adapter = GoAnywhere
	c.ArchiveMember = "data.zip"
	v, err := c.Resolve("TX", "201")
	if err != nil || v.Keep["county"][0] != "201" {
		t.Fatalf("county filter: %v %+v", err, v)
	}
}

func TestMappingKeysAreUniqueAfterNormalization(t *testing.T) {
	c := Config{Retrieval: Retrieval{Adapter: DirectHTTP, Format: "GPKG", Endpoint: "https://data.example.org/file"}, FieldMapping: map[string]string{"OBJECTID": "record"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.FieldMapping["objectid"] = "other"
	if c.Validate() == nil {
		t.Fatal("ambiguous field mapping accepted")
	}
}

func TestFederalClip(t *testing.T) {
	if FederalClip("boundaries.states") || !FederalClip("boundaries.counties") || !FederalClip("hydro.states") {
		t.Fatal("only the authoritative state outline can bypass federal clipping")
	}
}

func TestShareCountyTokens(t *testing.T) {
	cfg := Config{Retrieval: Retrieval{Adapter: GoAnywhere, Endpoint: "https://data.example.org/files", Format: "ESRI Shapefile", ArchiveMember: "well{county}.zip", Layer: "well{county}s"}}
	for _, code := range []string{"A10", "WEST", "001"} {
		v, err := cfg.Resolve("TX", code)
		if err != nil || v.Layer != "well"+code+"s" {
			t.Errorf("%q: %v", code, err)
		}
	}
	for _, code := range []string{"..", "1/2", "a-b", "A?"} {
		if _, err := cfg.Resolve("TX", code); err == nil {
			t.Errorf("unsafe %q", code)
		}
	}
}
