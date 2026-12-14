package migrations

import (
	"errors"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestMigrationFailureRetainsVersionOnly(t *testing.T) {
	err := &goose.PartialError{Failed: &goose.MigrationResult{Source: &goose.Source{Version: 12, Path: "private"}}, Err: errors.New("private")}
	if got := migrationFailure(err); got != "version 12: database error" {
		t.Fatal(got)
	}
}
