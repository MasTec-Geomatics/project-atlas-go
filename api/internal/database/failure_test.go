package database

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestFailureKind(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&pgconn.PgError{Code: "28P01", Message: "private"}, "SQLSTATE 28P01"},
		{&pgconn.PgError{Code: "private"}, "database error"},
		{syscall.ECONNREFUSED, "connection refused"},
		{context.Canceled, "cancelled"},
		{context.DeadlineExceeded, "timeout"},
		{errors.New("private"), "database error"},
	} {
		if got := FailureKind(fmt.Errorf("private: %w", tc.err)); got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
}
