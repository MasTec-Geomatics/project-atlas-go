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
	verifier, err := NewClerk(issuer, origin, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}))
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
