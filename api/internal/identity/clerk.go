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
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

type Clerk struct {
	issuer   string
	origin   string
	audience string
	keys     clerkKeys
}

// NewClerk pins an instance public key for the lifetime of the verifier.
func NewClerk(issuer, origin, audience string, keyPEM []byte) (*Clerk, error) {
	c, err := newClerk(issuer, origin, audience)
	if err != nil {
		return nil, err
	}
	key := parseClerkKey(keyPEM)
	if key == nil {
		return nil, errors.New("invalid Clerk session verification key")
	}
	c.keys.current.key = key
	return c, nil
}

// NewClerkFromFile refreshes a trusted local public key on demand. A missing
// or invalid file with no usable cached key makes verification unavailable.
func NewClerkFromFile(issuer, origin, audience, path string) (*Clerk, error) {
	c, err := newClerk(issuer, origin, audience)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("missing Clerk verification key path")
	}
	c.keys.path = path
	return c, nil
}

func newClerk(issuer, origin, audience string) (*Clerk, error) {
	issuerURL, err := url.Parse(issuer)
	if err != nil || issuerURL.Scheme != "https" || issuerURL.Hostname() == "" || issuerURL.User != nil ||
		strings.ContainsAny(issuer, "?#") {
		return nil, errors.New("Clerk issuer must be an HTTPS URL")
	}
	canonical, err := applicationOrigin(origin, os.Getenv("APP_ENV") == "development")
	if err != nil {
		return nil, err
	}
	if audience == "" || strings.TrimSpace(audience) != audience {
		return nil, errors.New("invalid Clerk API audience")
	}
	return &Clerk{issuer: issuer, origin: canonical, audience: audience}, nil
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

type sessionEvidence struct {
	AuthTime  *int64   `json:"auth_time"`
	FactorAge []*int64 `json:"fva"`
	Status    string   `json:"sts"`
}

func (c *Clerk) Verify(ctx context.Context, token string) (Subject, error) {
	if c == nil || ctx.Err() != nil {
		return Subject{}, ErrUnavailable
	}
	if token == "" || len(token) > 16384 {
		return Subject{}, ErrUnauthenticated
	}
	parsed, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil || len(parsed.Headers) != 1 || parsed.Headers[0].ExtraHeaders[jose.HeaderType] != "JWT" {
		return Subject{}, ErrUnauthenticated
	}
	keys, unavailable := c.keys.trusted()
	if ctx.Err() != nil {
		return Subject{}, ErrUnavailable
	}
	for _, key := range keys {
		if key == nil {
			continue
		}
		var claims clerk.SessionClaims
		var evidence sessionEvidence
		err = parsed.Claims(key, &claims, &evidence)
		if errors.Is(err, jose.ErrCryptoFailure) {
			continue
		}
		if err != nil {
			return Subject{}, ErrUnauthenticated
		}
		return c.subject(&claims, evidence)
	}
	if unavailable {
		return Subject{}, ErrUnavailable
	}
	return Subject{}, ErrUnauthenticated
}

func (c *Clerk) subject(claims *clerk.SessionClaims, evidence sessionEvidence) (Subject, error) {
	now := time.Now()
	if claims.ValidateWithLeeway(now, 0) != nil || claims.Expiry == nil || *claims.Expiry <= now.Unix() ||
		claims.Issuer != c.issuer || len(claims.Audience) != 1 || claims.Audience[0] != c.audience ||
		claims.AuthorizedParty != c.origin || strings.TrimSpace(claims.SessionID) == "" || strings.TrimSpace(claims.Subject) == "" ||
		len(claims.Actor) != 0 || (evidence.Status != "" && evidence.Status != "active") {
		return Subject{}, ErrUnauthenticated
	}
	subject := Subject{Issuer: claims.Issuer, Subject: claims.Subject, ExpiresAt: time.Unix(*claims.Expiry, 0).UTC()}
	if auth := evidence.AuthTime; auth != nil {
		if *auth <= 0 || *auth > now.Unix() || (claims.IssuedAt != nil && *auth > *claims.IssuedAt) {
			return Subject{}, ErrUnauthenticated
		}
		subject.AuthenticatedAt = time.Unix(*auth, 0).UTC()
	} else {
		subject.AuthenticatedAt = evidence.firstFactorTime(claims.IssuedAt)
	}
	return subject, nil
}

// Clerk reports age in whole minutes. Use the earliest possible first-factor
// verification, never iat alone, since the session token may have refreshed.
func (e sessionEvidence) firstFactorTime(issued *int64) time.Time {
	if issued == nil || len(e.FactorAge) != 2 || e.FactorAge[0] == nil || e.FactorAge[1] == nil || *e.FactorAge[1] < -1 {
		return time.Time{}
	}
	minutes := *e.FactorAge[0]
	if minutes < 0 || minutes >= *issued/60 {
		return time.Time{}
	}
	return time.Unix(*issued-(minutes+1)*60, 0).UTC()
}
