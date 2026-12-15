package execution

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
)

func TestOGRStalledReadHonorsLoadDeadline(t *testing.T) {
	binary, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Fatal(err)
	}
	// A local FIFO with no writer makes the real GDAL reader block without
	// involving a live provider or depending on the speed of a large sample.
	input := filepath.Join(t.TempDir(), "slow.geojson")
	if err := syscall.Mkfifo(input, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err = spatial.Transform(ctx, binary, input, "GeoJSON", "", 1<<20, io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled GDAL read returned %v", err)
	}
}
