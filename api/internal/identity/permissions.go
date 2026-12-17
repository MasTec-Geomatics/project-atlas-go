package identity

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity/identitydb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Permission string

const (
	ViewReference    Permission = "view_reference"
	SubmitLoads      Permission = "submit_loads"
	CancelLoads      Permission = "cancel_loads"
	RetryLoads       Permission = "retry_loads"
	InspectSources   Permission = "inspect_sources"
	CheckSources     Permission = "check_sources"
	ImportSources    Permission = "import_sources"
	EditSources      Permission = "edit_sources"
	RollbackSources  Permission = "rollback_sources"
	ScheduleLoads    Permission = "schedule_loads"
	PublishReference Permission = "publish_reference"
	ManageRegistry   Permission = "manage_registry"
)

type Authorizer struct {
	verifier Verifier
	atlas    *pgxpool.Pool
	queries  *identitydb.Queries
}

func NewAuthorizer(verifier Verifier, atlas *pgxpool.Pool) Authorizer {
	if atlas == nil {
		return Authorizer{}
	}
	return Authorizer{atlas: atlas, verifier: verifier, queries: identitydb.New(atlas)}
}

func (a Authorizer) Check(ctx context.Context, authorization string, permission Permission) (Subject, error) {
	if a.queries == nil {
		return Subject{}, ErrUnavailable
	}
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return a.deny(ctx, 0, permission, "invalid_session", ErrUnauthenticated)
	}
	if a.verifier == nil {
		return a.deny(ctx, 0, permission, "unavailable", ErrUnavailable)
	}
	subject, err := a.verifier.Verify(ctx, parts[1])
	if err != nil {
		if errors.Is(err, ErrUnauthenticated) {
			return a.deny(ctx, 0, permission, "invalid_session", ErrUnauthenticated)
		}
		return a.deny(ctx, 0, permission, "unavailable", ErrUnavailable)
	}
	return a.checkAccess(ctx, subject, permission, true)
}

// RecheckStream uses only the verified identity admitted to this response.
// The original credential cannot be refreshed on an open HTTP response.
func (a Authorizer) RecheckStream(ctx context.Context, actor Subject, permission Permission) error {
	if a.queries == nil || actor.EmployeeID <= 0 {
		return ErrUnavailable
	}
	_, err := a.checkAccess(ctx, actor, permission, false)
	return err
}

func (a Authorizer) checkAccess(ctx context.Context, subject Subject, permission Permission, admission bool) (Subject, error) {
	access, err := a.queries.ReferenceAccess(ctx, identitydb.ReferenceAccessParams{
		Issuer: subject.Issuer, Subject: subject.Subject, Permission: string(permission),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return a.deny(ctx, 0, permission, "not_linked", ErrForbidden)
	}
	if err != nil {
		return a.deny(ctx, 0, permission, "unavailable", ErrUnavailable)
	}
	// Session validity must cover the lookup, including a connection wait.
	if !admission && access.ID != subject.EmployeeID {
		return a.deny(ctx, 0, permission, "not_linked", ErrForbidden)
	}
	if admission && !time.Now().Before(subject.ExpiresAt) {
		return a.deny(ctx, access.ID, permission, "invalid_session", ErrUnauthenticated)
	}
	if !SessionCurrent(subject.AuthenticatedAt, access.AuthenticationCutoff) {
		return a.deny(ctx, access.ID, permission, "session_cutoff", ErrUnauthenticated)
	}
	if access.Status != "active" {
		return a.deny(ctx, access.ID, permission, "inactive", ErrForbidden)
	}
	if !access.Allowed {
		return a.deny(ctx, access.ID, permission, "missing_permission", ErrForbidden)
	}
	subject.EmployeeID = access.ID
	return subject, nil
}

func (a Authorizer) deny(ctx context.Context, employee int64, permission Permission, reason string, cause error) (Subject, error) {
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := database.WithApproval(audit, a.atlas, database.Decision{Scope: "audit"}, func(tx pgx.Tx) error {
		return identitydb.New(tx).DenyPermission(audit, identitydb.DenyPermissionParams{
			Employee: employee, Capability: string(permission), Reason: reason,
		})
	}); err != nil {
		return Subject{}, ErrUnavailable
	}
	return Subject{}, cause
}

// SessionCurrent requires authentication evidence whenever a cutoff exists.
// pgx represents PostgreSQL infinities separately from the zero Go time.
func SessionCurrent(authenticated time.Time, cutoff pgtype.Timestamptz) bool {
	return !cutoff.Valid || (cutoff.InfinityModifier == pgtype.Finite && !authenticated.IsZero() && !authenticated.Before(cutoff.Time))
}

// Actor preserves the reference database's text fields across provider changes.
// Historical subject-only strings remain untouched.
func (s Subject) Actor() string {
	return "employee:" + strconv.FormatInt(s.EmployeeID, 10)
}
