package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Verify that the host and API agree on the same signed credential, including
// the case where a legacy administrator must take precedence over a new user.
func TestIdentityCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := container.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const issuer = "https://fixture.clerk.accounts.dev"
	const origin = "https://atlas.example.org"
	if _, err := db.Exec(ctx, "INSERT INTO atlas_auth.reference_roles (issuer,subject,role,granted_by) VALUES ($1,'designated','admin','original')", issuer); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLERK_JWT_KEY_FILE", "")
	t.Setenv("CLERK_JWT_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	t.Setenv("ATLAS_PROVISION_DATABASE_URL", dsn)
	t.Setenv("CLERK_ISSUER", issuer)
	t.Setenv("ATLAS_API_AUDIENCE", "fixture-api")
	t.Setenv("ATLAS_WEB_ORIGIN", origin)
	t.Run("cancel idle input", func(t *testing.T) {
		reader, writer := io.Pipe()
		defer func() { _ = reader.Close() }()
		defer func() { _ = writer.Close() }()
		wait, stop := context.WithCancel(ctx)
		defer stop()
		done := make(chan error, 1)
		go func() {
			_, err := run(wait, reader)
			done <- err
		}()
		if _, err := writer.Write([]byte("{")); err != nil {
			t.Fatal(err)
		}
		stop()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled input: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("still waiting for EOF after cancellation")
		}
	})
	v, err := identity.ConfiguredVerifier()
	if err != nil {
		t.Fatal(err)
	}
	auth := identity.NewAuthorizer(v, db)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	issue := func(name string) input {
		t.Helper()
		now := time.Now()
		token, err := jwt.Signed(signer).Claims(map[string]any{
			"iss": issuer, "sub": name, "aud": "fixture-api", "azp": origin, "sid": "sess_fixture",
			"exp": now.Add(time.Minute).Unix(), "iat": now.Unix(), "fva": []int{0, -1},
		}).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return input{Token: token, Request: provision.Request{Action: provision.Bootstrap, Issuer: issuer, Subject: name, Approval: "IAM-1", Name: "Designated", Email: "admin@example.org"}}
	}
	invoke := func(in input) (int64, error) {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return run(ctx, io.NopCloser(bytes.NewReader(raw)))
	}
	if _, err := invoke(issue("unknown")); !errors.Is(err, provision.ErrDenied) {
		t.Fatalf("replaced existing administrator: %v", err)
	}
	in := issue("designated")
	header := "Bearer " + in.Token
	if _, err := auth.Check(ctx, header, identity.ManageRegistry); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("unlinked admin: %v", err)
	}
	id, err := invoke(in)
	if err != nil || id <= 0 {
		t.Fatalf("bootstrap: %v", err)
	}
	got, err := auth.Check(ctx, header, identity.ManageRegistry)
	if err != nil || got.EmployeeID != id {
		t.Fatalf("sign-in after bootstrap: %v", err)
	}
	if _, err := invoke(in); !errors.Is(err, provision.ErrDenied) {
		t.Fatalf("replay: %v", err)
	}
	var grantor string
	if err := db.QueryRow(ctx, "SELECT granted_by FROM atlas_auth.reference_roles WHERE subject='designated'").Scan(&grantor); err != nil || grantor != "original" {
		t.Fatalf("legacy grant changed: %v", err)
	}
}
