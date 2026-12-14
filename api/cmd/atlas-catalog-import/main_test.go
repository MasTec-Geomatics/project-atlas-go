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
