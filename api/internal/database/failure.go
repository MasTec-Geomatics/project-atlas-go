package database

import (
	"context"
	"errors"
	"net"
	"regexp"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

var sqlState = regexp.MustCompile("^[0-9A-Z]{5}$")

// FailureKind excludes database messages, addresses, queries and connection strings.
func FailureKind(err error) string {
	var pg *pgconn.PgError
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.As(err, &dns):
		return "name resolution failed"
	case errors.As(err, &pg) && sqlState.MatchString(pg.Code):
		return "SQLSTATE " + pg.Code
	default:
		return "database error"
	}
}
