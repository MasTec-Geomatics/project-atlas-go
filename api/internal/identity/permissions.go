package identity

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity/identitydb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Permission string

const (
	ViewReference   Permission = "view_reference"
	OperateLoads    Permission = "operate_loads"
	MaintainSources Permission = "maintain_sources"
	ManageRegistry  Permission = "manage_registry"
)

type Authorizer struct {
	verifier Verifier
	queries  *identitydb.Queries
}

func NewAuthorizer(verifier Verifier, atlas *pgxpool.Pool) Authorizer {
	return Authorizer{verifier: verifier, queries: identitydb.New(atlas)}
}

func (a Authorizer) Check(ctx context.Context, authorization string, permission Permission) (Subject, error) {
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return Subject{}, ErrUnauthenticated
	}
	if a.verifier == nil {
		return Subject{}, ErrUnavailable
	}
	subject, err := a.verifier.Verify(ctx, parts[1])
	if err != nil {
		return Subject{}, err
	}
	roles := []string{"admin"}
	switch permission {
	case ViewReference:
		roles = append(roles, "viewer", "operator", "maintainer")
	case OperateLoads:
		roles = append(roles, "operator", "maintainer")
	case MaintainSources:
		roles = append(roles, "maintainer")
	case ManageRegistry:
	default:
		return Subject{}, ErrForbidden
	}
	access, err := a.queries.ReferenceAccess(ctx, identitydb.ReferenceAccessParams{
		Issuer: subject.Issuer, Subject: subject.Subject, Roles: roles,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Subject{}, ErrForbidden
	}
	if err != nil {
		return Subject{}, ErrUnavailable
	}
	if cutoff := access.AuthenticationCutoff; cutoff.Valid && (subject.AuthenticatedAt.IsZero() || subject.AuthenticatedAt.Before(cutoff.Time)) {
		return Subject{}, ErrUnauthenticated
	}
	if access.Status != "active" || !access.Allowed {
		return Subject{}, ErrForbidden
	}
	subject.EmployeeID = access.ID
	return subject, nil
}

// Actor preserves the reference database's text fields across provider changes.
// Historical subject-only strings remain untouched.
func (s Subject) Actor() string {
	return "employee:" + strconv.FormatInt(s.EmployeeID, 10)
}
