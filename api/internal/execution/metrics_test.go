package execution

import (
	"testing"

	sdk "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func checkLoadMetrics(t *testing.T, s *Store, queued, running, canceled int64) {
	t.Helper()
	reader := sdk.NewManualReader()
	provider := sdk.NewMeterProvider(sdk.WithReader(reader))
	reg, err := s.observeLoads(provider.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reg.Unregister(); err != nil {
			t.Error(err)
		}
	}()
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch v := m.Data.(type) {
			case metricdata.Gauge[int64]:
				got[m.Name] = v.DataPoints[0].Value
			case metricdata.Sum[int64]:
				if !v.IsMonotonic {
					t.Fatal("outcomes must count terminal transitions")
				}
				for _, p := range v.DataPoints {
					status, ok := p.Attributes.Value("status")
					if !ok || p.Attributes.Len() != 1 {
						t.Fatal("unexpected labels")
					}
					got[status.AsString()] = p.Value
				}
			}
		}
	}
	if len(got) != 5 || got["atlas.loads.queued"] != queued || got["atlas.loads.running"] != running || got["canceled"] != canceled {
		t.Fatalf("unexpected load metrics: %v", got)
	}
}
