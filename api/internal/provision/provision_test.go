package provision

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestIdentityProvisioning(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := container.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	req := Request{Name: "Owner", Email: "test@example.org", Issuer: "trusted", Subject: "first"}
	now := time.Now()
	proof := identity.Subject{Issuer: req.Issuer, Subject: req.Subject, AuthenticatedAt: now, ExpiresAt: now.Add(time.Hour)}
	for _, bad := range []identity.Subject{{}, {Issuer: "other", Subject: req.Subject, AuthenticatedAt: now, ExpiresAt: proof.ExpiresAt}, {Issuer: req.Issuer, Subject: "wrong", AuthenticatedAt: now, ExpiresAt: proof.ExpiresAt}} {
		if _, err := Apply(ctx, db, req, bad); !errors.Is(err, ErrDenied) {
			t.Fatal("invalid bootstrap", err)
		}
	}
	id, err := Apply(ctx, db, req, proof)
	if err != nil || id <= 0 {
		t.Fatal(id, err)
	}
	if _, err := Apply(ctx, db, req, proof); !errors.Is(err, ErrDenied) {
		t.Fatal("bootstrap replay", err)
	}
	var ok bool
	if err := db.QueryRow(ctx, "SELECT atlas_auth.full_admin($1) AND EXISTS(TABLE atlas_auth.policy_activation)", id).Scan(&ok); err != nil || !ok {
		t.Fatal(err)
	}
}
