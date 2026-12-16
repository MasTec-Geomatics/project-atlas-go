package database

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// CommitRejected recognizes only a known unsent COMMIT, explicit rollback or definitive
// server rejection. A timeout alone says nothing about delivery.
func CommitRejected(err error) bool {
	if pgconn.SafeToRetry(err) || errors.Is(err, pgx.ErrTxCommitRollback) {
		return true
	}
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.SeverityUnlocalized == "ERROR" &&
		(strings.HasPrefix(pg.Code, "23") || pg.Code == "40001" || pg.Code == "40P01")
}
