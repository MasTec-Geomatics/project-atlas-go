package identity

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/clerk/clerk-sdk-go/v2/jwt"
)

var (
	ErrUnauthenticated = errors.New("a valid session is required")
	ErrForbidden       = errors.New("the session lacks the required Atlas role")
	ErrUnavailable     = errors.New("authorization is unavailable")
)

type Subject struct {
	Issuer  string
	Subject string
}

type Clerk struct {
	issuer string
	origin string
	key    *clerk.JSONWebKey
}

func NewClerk(issuer, origin string, keyPEM []byte) (*Clerk, error) {
	if !httpsURL(issuer, false) || !httpsURL(origin, true) {
		return nil, errors.New("Clerk issuer and application origin must be configured HTTPS URLs")
	}
	key, err := clerk.JSONWebKeyFromPEM(string(keyPEM))
	if err != nil || key == nil {
		return nil, errors.New("invalid Clerk session verification key")
	}
	return &Clerk{issuer: issuer, origin: origin, key: key}, nil
}

func httpsURL(raw string, origin bool) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && (!origin || u.Path == "")
}

func (c *Clerk) Verify(ctx context.Context, token string) (Subject, error) {
	if c == nil {
		return Subject{}, ErrUnavailable
	}
	if token == "" || len(token) > 16384 {
		return Subject{}, ErrUnauthenticated
	}
	claims, err := jwt.Verify(ctx, &jwt.VerifyParams{
		Token: token, JWK: c.key, ProxyURL: &c.issuer, Leeway: 5 * time.Second,
		AuthorizedPartyHandler: func(party string) bool { return party == c.origin },
	})
	if err != nil || claims.Issuer != c.issuer || claims.Expiry == nil ||
		strings.TrimSpace(claims.Subject) == "" || claims.SessionID == "" {
		return Subject{}, ErrUnauthenticated
	}
	return Subject{Issuer: claims.Issuer, Subject: claims.Subject}, nil
}
