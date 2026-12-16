package identity

import (
	"context"
	"errors"
	"time"
)

var (
	ErrUnauthenticated = errors.New("a valid session is required")
	ErrForbidden       = errors.New("the session lacks the required Atlas permission")
	ErrUnavailable     = errors.New("authorization is unavailable")
)

// Verifier authenticates bearer credentials without assigning Atlas permissions.
type Verifier interface {
	Verify(context.Context, string) (Subject, error)
}

type Subject struct {
	Issuer  string
	Subject string
	// EmployeeID comes from the active Atlas link, never from a token.
	EmployeeID int64
	// Zero when the adapter has no reliable evidence of authentication time.
	AuthenticatedAt time.Time
	ExpiresAt       time.Time
}
