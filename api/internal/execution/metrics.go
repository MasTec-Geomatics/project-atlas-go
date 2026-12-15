package execution

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// ObserveLoads samples durable executions, so retries, cancellations before
// claim and worker restarts cannot double-count terminal outcomes.
func (s *Store) ObserveLoads() (metric.Registration, error) {
	return s.observeLoads(otel.Meter("atlas/execution"))
}

func (s *Store) observeLoads(meter metric.Meter) (metric.Registration, error) {
	queued, err := meter.Int64ObservableGauge("atlas.loads.queued")
	if err != nil {
		return nil, err
	}
	running, err := meter.Int64ObservableGauge("atlas.loads.running")
	if err != nil {
		return nil, err
	}
	outcomes, err := meter.Int64ObservableCounter("atlas.loads.outcomes")
	if err != nil {
		return nil, err
	}
	return meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		counts, err := s.observeCounts(ctx)
		if err != nil {
			return err
		}
		observer.ObserveInt64(queued, counts["queued"])
		observer.ObserveInt64(running, counts["running"]+counts["reconciling"])
		for _, status := range []string{"succeeded", "failed", "canceled"} {
			observer.ObserveInt64(outcomes, counts[status], metric.WithAttributes(attribute.String("status", status)))
		}
		return nil
	}, queued, running, outcomes)
}
