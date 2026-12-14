package monitor

import (
	"context"
	"errors"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor/monitordb"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// A cancelled context must reach River even if cancellation interrupts the
// first database call, before the worker has received any targets.
func TestCheckShutdownPreservesCancellation(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://localhost:1/reference?sslmode=disable&pool_min_conns=0&pool_min_idle_conns=0")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	w := worker{checks: &Checks{q: monitordb.New(pool)}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.Work(ctx, &river.Job[checkJob]{JobRow: &rivertype.JobRow{Attempt: 4, MaxAttempts: 4}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}

func TestProbeUsesCurrentProviderPolicyAndInstalledValidatorIdentity(t *testing.T) {
	const oldPolicy = `{"allowed_hosts":["removed.example.org"],"minimum_spacing_millis":1000}`
	const currentPolicy = `{"allowed_hosts":["allowed.example.org"],"minimum_spacing_millis":9000}`
	installed := []execution.RevisionSnapshot{{
		RevisionID: 17, SourceID: 1, ProviderID: 2, Fingerprint: []byte("same"), RequestPolicy: []byte(oldPolicy),
	}}
	current := []executiondb.SelectRevisionsRow{{
		ID: 23, SourceID: 1, ProviderID: 2, RetrievalFingerprint: []byte("same"), RequestPolicy: []byte(currentPolicy),
	}}
	eligible, ok := checkSources(installed, current)
	if !ok || len(eligible) != 1 || eligible[0].RevisionID != 17 || string(eligible[0].RequestPolicy) != currentPolicy {
		t.Fatalf("wrong validator identity or policy: %+v", eligible)
	}
	current[0].RetrievalFingerprint = []byte("changed")
	if _, ok := checkSources(installed, current); ok {
		t.Fatal("compared unrelated retrievals")
	}
}
