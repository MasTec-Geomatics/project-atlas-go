package identity

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	fixtureIssuer   = "https://atlas-fixture.clerk.accounts.dev"
	fixtureOrigin   = "https://atlas.example.org"
	fixtureAudience = "atlas-api-test"
)

func newClerkKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return private, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})
}

func clerkClaims() map[string]any {
	return map[string]any{
		"iss": fixtureIssuer, "aud": fixtureAudience, "sub": "user_fixture", "azp": fixtureOrigin,
		"sid": "sess_fixture", "exp": time.Now().Add(10 * time.Minute).Unix(), "iat": time.Now().Unix(),
	}
}

func clerkToken(t *testing.T, key *rsa.PrivateKey, algorithm jose.SignatureAlgorithm, typ jose.ContentType, claims map[string]any) string {
	t.Helper()
	opts := &jose.SignerOptions{}
	if typ != "" {
		opts.WithType(typ)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: algorithm, Key: key}, opts)
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestClerkSessionContract(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	key, public := newClerkKey(t)
	v, err := NewClerk(fixtureIssuer, fixtureOrigin, fixtureAudience, public)
	if err != nil {
		t.Fatal(err)
	}
	valid := clerkClaims()
	reject := func(t *testing.T, token string) {
		t.Helper()
		if _, err := v.Verify(t.Context(), token); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("want invalid session, got %v", err)
		}
	}
	for name, edits := range map[string]map[string]any{
		"no audience":              {"aud": nil},
		"wrong audience":           {"aud": "another-api"},
		"mixed audiences":          {"aud": []string{"another-api", fixtureAudience}},
		"missing session":          {"sid": nil},
		"blank session":            {"sid": " "},
		"pending session":          {"sts": "pending"},
		"impersonation":            {"act": map[string]string{"sub": "someone_else"}},
		"missing subject":          {"sub": nil},
		"blank subject":            {"sub": " "},
		"missing authorized party": {"azp": nil},
		"future nbf":               {"nbf": time.Now().Add(time.Minute).Unix()},
		"future iat":               {"iat": time.Now().Add(time.Minute).Unix()},
		"future authentication":    {"auth_time": time.Now().Add(time.Minute).Unix()},
		"invalid authentication":   {"auth_time": "yesterday"},
		"negative authentication":  {"auth_time": -1},
	} {
		t.Run(name, func(t *testing.T) {
			claims := maps.Clone(valid)
			for k, value := range edits {
				if value == nil {
					delete(claims, k)
				} else {
					claims[k] = value
				}
			}
			reject(t, clerkToken(t, key, jose.RS256, "JWT", claims))
		})
	}
	reject(t, clerkToken(t, key, jose.RS512, "JWT", valid))
	reject(t, clerkToken(t, key, jose.RS256, "at+jwt", valid))
	reject(t, clerkToken(t, key, jose.RS256, "", valid))
	reject(t, "eyJhbGciOiJub25lIiwidHlwIjoiSldUIn0.e30.")
	reject(t, "test:admin")
}

func TestClerkAuthenticationTime(t *testing.T) {
	key, public := newClerkKey(t)
	v, err := NewClerk(fixtureIssuer, fixtureOrigin, fixtureAudience, public)
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Now().Add(-time.Minute).Unix()
	for _, tc := range []struct {
		name  string
		extra map[string]any
		want  int64
	}{
		{"no evidence", nil, 0},
		{"authentication time", map[string]any{"auth_time": issued - 20}, issued - 20},
		{"factor age", map[string]any{"fva": []int{3, -1}}, issued - 240},
		{"just verified", map[string]any{"fva": []int{0, 0}}, issued - 60},
		{"no factor", map[string]any{"fva": []int{-1, -1}}, 0},
		{"missing issue time", map[string]any{"fva": []int{1, 0}, "iat": nil}, 0},
		{"malformed ages", map[string]any{"fva": []int{0}}, 0},
		{"null age", map[string]any{"fva": []any{nil, 2}}, 0},
		{"overflow", map[string]any{"fva": []int64{1 << 62, -1}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := clerkClaims()
			claims["iat"] = issued
			claims["org_role"] = "admin"
			claims["v"] = 2
			maps.Copy(claims, tc.extra)
			got, err := v.Verify(t.Context(), clerkToken(t, key, jose.RS256, "JWT", claims))
			if err != nil {
				t.Fatal(err)
			}
			want := Subject{Issuer: fixtureIssuer, Subject: "user_fixture", ExpiresAt: time.Unix(claims["exp"].(int64), 0).UTC()}
			if tc.want != 0 {
				want.AuthenticatedAt = time.Unix(tc.want, 0).UTC()
			}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestClerkFileRotation(t *testing.T) {
	old, oldPEM := newClerkKey(t)
	next, nextPEM := newClerkKey(t)
	path := filepath.Join(t.TempDir(), "verification.pem")
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		v, err := NewClerkFromFile(fixtureIssuer, fixtureOrigin, fixtureAudience, path)
		if err != nil {
			t.Fatal(err)
		}
		a := clerkToken(t, old, jose.RS256, "JWT", clerkClaims())
		b := clerkToken(t, next, jose.RS256, "JWT", clerkClaims())
		check := func(token string, want error) {
			t.Helper()
			if _, err := v.Verify(t.Context(), token); !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
		}
		check(a, ErrUnavailable)
		write(oldPEM)
		time.Sleep(30 * time.Second)
		check(a, nil)
		check(b, ErrUnauthenticated)
		write(nextPEM)
		time.Sleep(30 * time.Second)
		check(b, nil)
		check(a, nil)
		time.Sleep(90 * time.Second)
		check(a, ErrUnauthenticated)
		check(b, nil)
		write([]byte("broken"))
		time.Sleep(30 * time.Second)
		check(b, nil)
		check(a, ErrUnavailable)
		time.Sleep(90 * time.Second)
		check(b, ErrUnavailable)
		write(nextPEM)
		time.Sleep(30 * time.Second)
		check(b, nil)
	})
}

func TestClerkConfiguration(t *testing.T) {
	_, public := newClerkKey(t)
	for _, aud := range []string{"", " ", " audience "} {
		if _, err := NewClerk(fixtureIssuer, fixtureOrigin, aud, public); err == nil {
			t.Fatal("accepted invalid audience")
		}
	}
	if _, err := NewClerkFromFile(fixtureIssuer, fixtureOrigin, fixtureAudience, ""); err == nil {
		t.Fatal("accepted empty key path")
	}
	if _, err := NewClerk(fixtureIssuer, fixtureOrigin, fixtureAudience, []byte("bad")); err == nil {
		t.Fatal("accepted malformed key")
	}
	if _, err := NewClerk(fixtureIssuer, fixtureOrigin, fixtureAudience, append(public, public...)); err == nil {
		t.Fatal("accepted ambiguous key bundle")
	}
	var unavailable *Clerk
	if _, err := unavailable.Verify(t.Context(), "invalid"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
