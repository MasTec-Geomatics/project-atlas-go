package httpapi

import (
	"encoding/json"
	"testing"
)

func TestPatchOmissionAndExplicitNull(t *testing.T) {
	for _, input := range []string{`{}`, `{"license":null}`, `{"keep":null}`, `{"license":"new"}`, `{"is_enabled":false}`, `{"is_heavy":false}`} {
		var patch SourceUpdate
		if err := json.Unmarshal([]byte(input), &patch); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(patch)
		if err != nil || string(encoded) != input {
			t.Errorf("%s became %s: %v", input, encoded, err)
		}
	}
}
