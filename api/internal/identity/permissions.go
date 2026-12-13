package identity

import (
	"context"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity/identitydb"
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
	verifier *Clerk
	queries  *identitydb.Queries
}

func NewAuthorizer(verifier *Clerk, atlas *pgxpool.Pool) Authorizer {
	return Authorizer{verifier: verifier, queries: identitydb.New(atlas)}
}

func (a Authorizer) Check(ctx context.Context, authorization string, permission Permission) (Subject, error) {
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return Subject{}, ErrUnauthenticated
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
	allowed, err := a.queries.HasReferenceRole(ctx, identitydb.HasReferenceRoleParams{
		Issuer: subject.Issuer, Subject: subject.Subject, Roles: roles,
	})
	if err != nil {
		return Subject{}, ErrUnavailable
	}
	if !allowed {
		return Subject{}, ErrForbidden
	}
	return subject, nil
}
