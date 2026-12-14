package monitor

import (
	"context"
	"errors"
	"testing"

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
