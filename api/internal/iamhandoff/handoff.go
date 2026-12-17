// Package iamhandoff handles synchronous credential redemption. Neither the
// password nor its verifier belongs in a durable job or a retry buffer.
package iamhandoff

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"golang.org/x/text/secure/precis"
)

type Client struct {
	url  string
	http *http.Client
}

type envelope struct {
	Command  dbaccess.Redemption
	Verifier string
}

func certificates() (*tls.Config, error) {
	pem, err := os.ReadFile(os.Getenv("ATLAS_IAM_CA"))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid IAM trust root")
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("ATLAS_IAM_CERT"), os.Getenv("ATLAS_IAM_KEY"))
	if err != nil {
		return nil, errors.New("invalid IAM certificate or key")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, RootCAs: roots}, nil
}

func ServerTLS() (*tls.Config, error) {
	cfg, err := certificates()
	if err != nil {
		return nil, err
	}
	cfg.ClientCAs = cfg.RootCAs
	cfg.ClientAuth = tls.RequireAndVerifyClientCert
	cfg.VerifyConnection = func(state tls.ConnectionState) error { return state.PeerCertificates[0].VerifyHostname("api") }
	return cfg, nil
}

func ConfiguredClient() (*Client, error) {
	endpoint := os.Getenv("ATLAS_IAM_ENDPOINT")
	if endpoint == "" {
		return nil, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("invalid IAM endpoint")
	}
	cfg, err := certificates()
	if err != nil {
		return nil, err
	}
	return &Client{url: endpoint + "/credential", http: &http.Client{
		Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func scram(password string) (string, error) {
	if utf8.RuneCountInString(password) > 1024 || strings.TrimSpace(password) == "" {
		return "", dbaccess.ErrInvalid
	}
	// Require a stable representation. Clients may fall back to raw bytes
	// for characters absent from the SASLprep Unicode version.
	prepared, err := precis.OpaqueString.String(password)
	if err != nil || prepared != password {
		return "", dbaccess.ErrInvalid
	}
	var salt [16]byte
	rand.Read(salt[:])
	key, err := pbkdf2.Key(sha256.New, prepared, salt[:], 32768, 32)
	if err != nil {
		return "", identity.ErrUnavailable
	}
	derive := func(label string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(label))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(derive("Client Key"))
	enc := base64.StdEncoding.EncodeToString
	return "SCRAM-SHA-256$32768:" + enc(salt[:]) + "$" + enc(stored[:]) + ":" + enc(derive("Server Key")), nil
}

var failures = map[int]error{
	400: dbaccess.ErrInvalid, 401: identity.ErrUnauthenticated, 403: identity.ErrForbidden, 409: dbaccess.ErrConflict,
}

func (c *Client) Send(ctx context.Context, auth string, cmd dbaccess.Redemption, password string) (dbaccess.Status, error) {
	var result dbaccess.Status
	if c == nil {
		return result, identity.ErrUnavailable
	}
	verifier, err := scram(password)
	if err != nil {
		return result, err
	}
	body, err := json.Marshal(envelope{cmd, verifier})
	if err != nil {
		return result, identity.ErrUnavailable
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return result, identity.ErrUnavailable
	}
	r.Header.Set("Authorization", auth)
	resp, err := c.http.Do(r)
	if err != nil {
		return result, identity.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if e := failures[resp.StatusCode]; e != nil {
		return result, e
	}
	if resp.StatusCode != 200 || json.UnmarshalRead(io.LimitReader(resp.Body, 64<<10), &result) != nil || result.Version <= 0 {
		return dbaccess.Status{}, identity.ErrUnavailable
	}
	return result, nil
}

type Redeem func(context.Context, string, dbaccess.Redemption, string) (dbaccess.Status, error)

func Handler(redeem Redeem) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.PeerCertificates[0].VerifyHostname("api") != nil {
			w.WriteHeader(403)
			return
		}
		var e envelope
		if r.Method != "POST" || r.URL.RequestURI() != "/credential" || len(r.Header.Values("Authorization")) != 1 || json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 8192), &e, json.RejectUnknownMembers(true)) != nil {
			w.WriteHeader(400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		result, err := redeem(ctx, r.Header.Get("Authorization"), e.Command, e.Verifier)
		if errors.Is(err, dbaccess.ErrDenied) {
			err = identity.ErrForbidden
		}
		if err != nil {
			for code, cause := range failures {
				if errors.Is(err, cause) {
					w.WriteHeader(code)
					return
				}
			}
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, result)
	})
}
