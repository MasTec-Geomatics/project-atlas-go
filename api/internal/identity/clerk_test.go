package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func TestClerkRejectsUntrustedClaims(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	const issuer = "https://atlas-fixture.clerk.accounts.dev"
	const origin = "https://atlas.example.org"
	publicKey := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})
	verifier, err := NewClerk(issuer, "https://ATLAS.example.org:443", publicKey)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, tc := range []struct {
		name, issuer, origin, session string
		expiration                    *jwt.NumericDate
		signer                        *rsa.PrivateKey
		ok                            bool
	}{
		{"trusted", issuer, origin, "sess_fixture", jwt.NewNumericDate(now.Add(time.Minute)), key, true},
		{"issuer", "https://other.clerk.accounts.dev", origin, "sess_fixture", jwt.NewNumericDate(now.Add(time.Minute)), key, false},
		{"origin", issuer, "https://elsewhere.example.org", "sess_fixture", jwt.NewNumericDate(now.Add(time.Minute)), key, false},
		{"expired", issuer, origin, "sess_fixture", jwt.NewNumericDate(now.Add(-time.Minute)), key, false},
		{"no expiry", issuer, origin, "sess_fixture", nil, key, false},
		{"not a session", issuer, origin, "", jwt.NewNumericDate(now.Add(time.Minute)), key, false},
		{"unsigned by trusted key", issuer, origin, "sess_fixture", jwt.NewNumericDate(now.Add(time.Minute)), other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: tc.signer}, nil)
			if err != nil {
				t.Fatal(err)
			}
			token, err := jwt.Signed(signer).
				Claims(jwt.Claims{Issuer: tc.issuer, Subject: "user_fixture", Expiry: tc.expiration}).
				Claims(map[string]any{"azp": tc.origin, "sid": tc.session}).Serialize()
			if err != nil {
				t.Fatal(err)
			}
			got, err := verifier.Verify(context.Background(), token)
			if tc.ok {
				if err != nil || got.Subject != "user_fixture" || got.Issuer != issuer {
					t.Fatalf("failed trusted session: %+v %v", got, err)
				}
			} else if err == nil {
				t.Fatal("accepted untrusted session")
			}
		})
	}
}

func TestDevelopmentOrigin(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})
	const issuer = "https://atlas-fixture.clerk.accounts.dev"
	const origin = "http://127.0.0.1:18000"
	for _, env := range []string{"", "production", "demonstration"} {
		t.Setenv("APP_ENV", env)
		if _, err := NewClerk(issuer, origin, publicKey); err == nil {
			t.Fatalf("accepted HTTP in %q", env)
		}
	}
	t.Setenv("APP_ENV", "development")
	for _, origin := range []string{"http://localhost.evil.test", "http://user@127.0.0.1", "http://127.0.0.1/path", "http://127.0.0.1:65536", "https://atlas.example.org?x=1", "https://atlas.example.org#x"} {
		if _, err := NewClerk(issuer, origin, publicKey); err == nil {
			t.Fatalf("accepted %q", origin)
		}
	}
	if _, err := NewClerk(origin, origin, publicKey); err == nil {
		t.Fatal("accepted HTTP issuer")
	}
	verifier, err := NewClerk(issuer, origin, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, party := range []string{origin, "http://localhost:18000", "http://127.0.0.1:18001", "https://127.0.0.1:18000"} {
		token, err := jwt.Signed(signer).
			Claims(jwt.Claims{Issuer: issuer, Subject: "user_fixture", Expiry: jwt.NewNumericDate(time.Now().Add(time.Minute))}).
			Claims(map[string]any{"azp": party, "sid": "sess_fixture"}).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := verifier.Verify(t.Context(), token); (err == nil) != (party == origin) {
			t.Fatalf("party %q: %v", party, err)
		}
	}
}
