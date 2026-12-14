package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestImportFailureIsSafe(t *testing.T) {
	err := importFailure(&registry.ImportError{SourceID: 42, Err: &pgconn.PgError{Code: "23505", Message: "private"}})
	if !strings.Contains(err.Error(), "42") || !strings.Contains(err.Error(), "23505") || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	if strings.Contains(importFailure(errors.New("private")).Error(), "private") {
		t.Fatal("raw error disclosed")
	}
}

func TestImportConfigurationFailureIsSafe(t *testing.T) {
	cause := errors.Join(registry.ErrSourceConfiguration, errors.New("private provider detail"))
	for _, tc := range []struct {
		err  error
		want string
	}{
		{cause, "catalog configuration failed: invalid_source_configuration"},
		{&registry.ImportError{SourceID: 42, Err: cause}, "catalog configuration failed for source 42: invalid_source_configuration"},
	} {
		if got := importFailure(tc.err).Error(); got != tc.want {
			t.Errorf("unexpected classification: %q", got)
		}
	}
}
