package database

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestCommitRejected(t *testing.T) {
	for _, tc := range []struct {
		err      error
		rejected bool
	}{
		{pgx.ErrTxCommitRollback, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "23505"}, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "40001"}, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "40P01"}, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "40003"}, false},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "08007"}, false},
		{&pgconn.PgError{SeverityUnlocalized: "FATAL", Code: "40001"}, false},
		{context.Canceled, false},
		{context.DeadlineExceeded, false},
	} {
		if CommitRejected(tc.err) != tc.rejected {
			t.Errorf("unexpected commit classification for %v", tc.err)
		}
	}
}
