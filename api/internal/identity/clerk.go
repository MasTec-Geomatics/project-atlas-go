package identity

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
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
	issuerURL, err := url.Parse(issuer)
	if err != nil || issuerURL.Scheme != "https" || issuerURL.Hostname() == "" || issuerURL.User != nil ||
		strings.ContainsAny(issuer, "?#") {
		return nil, errors.New("Clerk issuer must be an HTTPS URL")
	}
	canonical, err := applicationOrigin(origin, os.Getenv("APP_ENV") == "development")
	if err != nil {
		return nil, err
	}
	key, err := clerk.JSONWebKeyFromPEM(string(keyPEM))
	if err != nil || key == nil {
		return nil, errors.New("invalid Clerk session verification key")
	}
	return &Clerk{issuer: issuer, origin: canonical, key: key}, nil
}

// Match Clerk's azp to one browser origin. Only development on loopback
// may use the HTTP listener exposed by the local Traefik stack.
func applicationOrigin(raw string, development bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || strings.ContainsAny(raw, "?#") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("ATLAS_WEB_ORIGIN must be an origin without a path, credentials, query or fragment")
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	localHTTP := development && loopback && u.Scheme == "http"
	if u.Scheme != "https" && !localHTTP {
		return "", errors.New("ATLAS_WEB_ORIGIN requires HTTPS outside loopback development")
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", errors.New("invalid ATLAS_WEB_ORIGIN port")
		}
		defaultPort := u.Scheme == "https" && n == 443 || u.Scheme == "http" && n == 80
		if !defaultPort {
			host += ":" + strconv.FormatUint(n, 10)
		}
	}
	return u.Scheme + "://" + host, nil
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
