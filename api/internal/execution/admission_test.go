package execution

import (
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
)

func TestLoadAdmission(t *testing.T) {
	limits := LoadLimits{Total: 4, Heavy: 1, PerHost: 2, HostLimits: map[string]int{"single.test": 1}}
	rows := []executiondb.AdmissionLoadsRow{
		{ID: 1, Heavy: true, Endpoints: []string{"https://a.test/path", "https://A.test:443/data", "https://single.test/"}},
		{ID: 2, Endpoints: []string{"https://b.test/x"}},
	}
	tests := []struct {
		name      string
		candidate executiondb.AdmissionLoadsRow
		allowed   bool
	}{
		{"heavy already occupied", executiondb.AdmissionLoadsRow{Heavy: true, Endpoints: []string{"https://c.test"}}, false},
		{"host override", executiondb.AdmissionLoadsRow{Endpoints: []string{"https://b.test", "https://SINGLE.test/"}}, false},
		{"one use per host within a load", executiondb.AdmissionLoadsRow{Endpoints: []string{"https://a.test"}}, true},
		{"light can bypass", executiondb.AdmissionLoadsRow{Endpoints: []string{"https://c.test"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.candidate.ID = 3
			got, err := limits.allows(3, append(rows, tt.candidate))
			if err != nil || got != tt.allowed {
				t.Fatalf("allowed=%v err=%v", got, err)
			}
		})
	}
	limits.Total = 2
	if ok, err := limits.allows(3, append(rows, executiondb.AdmissionLoadsRow{ID: 3})); err != nil || ok {
		t.Fatalf("global cap allowed=%v err=%v", ok, err)
	}
	limits.Total = 4
	limits.PerHost = 1
	if ok, err := limits.allows(3, append(rows, executiondb.AdmissionLoadsRow{ID: 3, Endpoints: []string{"https://B.test"}})); err != nil || ok {
		t.Fatalf("host cap allowed=%v err=%v", ok, err)
	}
}
