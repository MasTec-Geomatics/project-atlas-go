package execution

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestLoadFailureRedaction(t *testing.T) {
	const secret = "SELECT private FROM /tmp/data.zip?token=sensitive"
	for _, tc := range []struct {
		err  error
		code string
	}{
		{syscall.ENOSPC, "storage_full"},
		{&pgconn.PgError{Code: "53100", Message: secret}, "storage_full"},
		{&pgconn.PgError{Code: "55P03", Message: secret}, "database_busy"},
		{context.Canceled, "cancellation"},
		{context.DeadlineExceeded, "deadline_expiration"},
		{zip.ErrFormat, "invalid_archive"},
		{artifact.ErrCorrupt, "artifact_corrupt"},
		{spatial.ErrDatasetSelection, "dataset_selection"},
		{spatial.ErrMissingField, "missing_field"},
		{spatial.ErrInvalidGeometry, "invalid_geometry"},
		{spatial.ErrMissingOutline, "missing_state_outline"},
		{spatial.ErrTransform, "transform_failure"},
		{&acquisition.Failure{Kind: acquisition.RateLimited, Status: 429}, "http_rate_limited"},
		{&acquisition.Failure{Kind: acquisition.FailureKind(secret)}, "stage_failure"},
		{errors.New(secret), "stage_failure"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			got := FailureCategory(fmt.Errorf("%s: %w", secret, tc.err), "stage_failure")
			if got != tc.code {
				t.Errorf("got %s, want %s", got, tc.code)
			}
			message := FailureMessage(got)
			if strings.Contains(message, "sensitive") || !strings.Contains(message, got) || len(message) <= len(got)+4 {
				t.Errorf("unsafe or unhelpful failure %q", message)
			}
		})
	}
	if strings.Contains(FailureMessage(secret), "sensitive") {
		t.Fatal("unknown stored category leaked")
	}
}
