package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
)

type batchFixture struct{ LoadQueries }

func (batchFixture) BatchTargets(context.Context) ([]executiondb.BatchTargetsRow, error) {
	good := []byte(`{"adapter":"http","format":"GPKG","endpoint":"https://data.example.org/roads"}`)
	bad := []byte(`{"adapter":"http","format":"GPKG","endpoint":"https://data.example.org:invalid/features.zip?token=private"}`)
	return []executiondb.BatchTargetsRow{
		{DatasetID: 1, PublicationSchema: "transportation", PublicationTable: "roads", Configuration: good},
		{DatasetID: 1, PublicationSchema: "transportation", PublicationTable: "roads", State: "TX", Configuration: bad},
	}, nil
}

func (batchFixture) ActiveLoadScopes(context.Context) ([]executiondb.ActiveLoadScopesRow, error) {
	return []executiondb.ActiveLoadScopesRow{{DatasetID: 1, State: "AL"}, {DatasetID: 1, State: "OK"}}, nil
}

func TestBatchValidationReportsOrderedProblems(t *testing.T) {
	const layer = "transportation.roads"
	q := batchFixture{}
	_, _, problems, err := validateBatch(t.Context(), q, []LoadRequest{{Layer: layer, State: "OK"}, {Layer: layer, State: "TX"}, {Layer: layer, State: "TX"}})
	if err != nil || len(problems) != 1 || problems[0] != "transportation.roads in TX: The provider URL is invalid. Check the source link." {
		t.Fatalf("invalid target exposed provider details or skipped precedence: %v %v", problems, err)
	}
	_, _, problems, err = validateBatch(t.Context(), q, []LoadRequest{{Layer: layer, State: "OK"}, {Layer: layer, State: "AL"}, {Layer: layer, State: "OK"}})
	if err != nil || len(problems) != 2 || problems[0] != "transportation.roads in OK is already loading" || problems[1] != "transportation.roads in AL is already loading" {
		t.Fatalf("unordered or partial busy feedback: %v %v", problems, err)
	}
	batch, accepted, problems, err := validateBatch(t.Context(), q, []LoadRequest{{Layer: layer, State: "TX", FederalOnly: new(true)}})
	if err != nil || len(problems) != 0 || len(batch) != 1 || !batch[0].FederalOnly || len(accepted) != 1 {
		t.Fatalf("federal source incorrectly rejected: %v %v", problems, err)
	}
}

func TestCheckpointBeforePublication(t *testing.T) {
	for stage, want := range map[string]string{"record": "copying", "stage": "copying", "publish": "swapping", "transforming": "transforming"} {
		if got := loadStage(stage); got == nil || *got != want {
			t.Errorf("%s should report %s", stage, want)
		}
	}
}

func TestLoadOptionalPropertyCase(t *testing.T) {
	const start = `{"layer":"boundaries.counties","state":"TX",`
	for _, field := range []string{`"EXPECTED_PUBLICATION_ID":null`, `"Federal_Only":null`, `"Expected_Publication_Id":"2","EXPECTED_PUBLICATION_ID":null`} {
		if _, invalid := decodeLoadPairs([]json.RawMessage{[]byte(start + field + "}")}); len(invalid) != 1 {
			t.Errorf("accepted %s", field)
		}
	}
	pairs, invalid := decodeLoadPairs([]json.RawMessage{[]byte(start + `"Federal_Only":true,"EXPECTED_PUBLICATION_ID":"2"}`)})
	if len(invalid) != 0 || pairs[0].FederalOnly == nil || !*pairs[0].FederalOnly || pairs[0].ExpectedPublicationId == nil || *pairs[0].ExpectedPublicationId != "2" {
		t.Fatalf("lost conditional request: %v %v", pairs, invalid)
	}
}
