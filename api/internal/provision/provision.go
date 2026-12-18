// Package provision initializes Atlas once from a verified host session.
package provision

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision/provisiondb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrDenied = errors.New("administrator initialization denied")

type Request struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
	Name    string `json:"name"`
	Email   string `json:"email"`
}

func Fresh(s identity.Subject, now time.Time) bool {
	return !s.AuthenticatedAt.IsZero() && !s.AuthenticatedAt.After(now) &&
		now.Before(s.AuthenticatedAt.Add(5*time.Minute)) && now.Before(s.ExpiresAt)
}

func Apply(ctx context.Context, db *pgxpool.Pool, req Request, actor identity.Subject) (int64, error) {
	if actor.Issuer == "" || actor.Subject == "" || req.Issuer != actor.Issuer || req.Subject != actor.Subject ||
		strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Email) == "" || !Fresh(actor, time.Now()) {
		return 0, ErrDenied
	}
	var id int64
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := provisiondb.New(tx)
		if err := q.LockPolicy(ctx); err != nil {
			return err
		}
		ok, err := q.CanBootstrap(ctx, provisiondb.CanBootstrapParams{Issuer: actor.Issuer, Subject: actor.Subject})
		if err != nil {
			return err
		}
		if !ok.Valid || !ok.Bool || !Fresh(actor, time.Now()) {
			return ErrDenied
		}
		id, err = q.CreateUser(ctx, provisiondb.CreateUserParams{Name: req.Name, Email: req.Email})
		if err != nil {
			return err
		}
		if err := q.Link(ctx, provisiondb.LinkParams{UserID: id, Issuer: actor.Issuer, Subject: actor.Subject}); err != nil {
			return err
		}
		if err := q.AssignAdmin(ctx, id); err != nil {
			return err
		}
		if err := q.SealBootstrap(ctx, id); err != nil {
			return err
		}
		return q.ActivatePolicy(ctx)
	})
	if errors.Is(err, ErrDenied) {
		return 0, ErrDenied
	}
	if err != nil {
		return 0, fmt.Errorf("administrator initialization %s, check state before retrying", database.FailureKind(err))
	}
	return id, nil
}
