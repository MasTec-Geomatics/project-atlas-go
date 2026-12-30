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
		{&acquisition.Failure{Kind: acquisition.Incomplete, Detail: "arcgis_index_mismatch"}, "arcgis_index_mismatch"},
		{&acquisition.Failure{Kind: acquisition.InvalidResponse, Detail: acquisition.FailureKind(secret)}, "invalid_response"},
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

func TestStopAcquisitionRetry(t *testing.T) {
	for _, tc := range []struct {
		cause error
		stop  bool
	}{
		{fmt.Errorf("acquire: %w", &acquisition.Failure{Kind: acquisition.InvalidResponse}), true},
		{&acquisition.Failure{Kind: acquisition.ProviderFailure, Retryable: true}, false},
		{&acquisition.Failure{Kind: acquisition.RateLimited, Retryable: true}, true},
		{errors.New("transient"), false},
		{spatial.ErrTransformSize, true},
		{spatial.ErrDatasetSelection, true},
	} {
		if stopAcquisitionRetry(tc.cause) != tc.stop {
			t.Errorf("wrong disposition for %v", tc.cause)
		}
	}
}
