package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImportEnvelope(t *testing.T) {
	for _, input := range []string{
		`{"sources":[{}]}`, `{"apply":null,"sources":[{}]}`,
		`{"apply":true,"sources":[{}],"unexpected":true}`,
		`{"apply":true,"sources":[{}]} {}`,
		`{"apply":true,"sources":[` + strings.Repeat("{},", 500) + "{}]}",
		`{"apply":true,"sources":[{}]}` + strings.Repeat(" ", 4<<20),
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(input))
		if _, _, err := decodeImport(httptest.NewRecorder(), r); err == nil {
			t.Errorf("accepted malformed import of %d bytes", len(input))
		}
	}
}

func TestImportDefinitionValues(t *testing.T) {
	const base = `{"layer":"hydro.fixture","download_url":"https://data.example.org/file","format":"GPKG","access_type":"file",`
	for _, extra := range []string{`"is_enabled":null`, `"IS_HEAVY":null`, `"clip_to_state":null`, `"keep":{"CODE":[null]}`, `"attribution":"x\u0000"`, `"keep":{"CODE":["x\u0000"]}`} {
		if importDefinition([]byte(base+extra+"}")).Layer != "" {
			t.Errorf("accepted %s", extra)
		}
	}
	if got := importDefinition([]byte(base + `"keep":{"CODE":[""]},"license":null}`)); got.Layer == "" || !got.Enabled {
		t.Fatal("valid entry rejected or disabled")
	}
}
