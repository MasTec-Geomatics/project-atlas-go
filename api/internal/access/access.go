// Package access manages Atlas users, roles and their assignments.
package access

import (
	"context"
	"errors"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/access/accessdb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalid  = errors.New("invalid access change")
	ErrConflict = errors.New("stale or duplicate access change")
)

type Directory struct {
	Users       []accessdb.UsersRow
	Roles       []accessdb.RolesRow
	Assignments []accessdb.AssignmentsRow
	Permissions []string
}

type Change struct {
	Action, Name, Email, Subject, Assignment string
	UserID, RoleID, Version                  int64
	Permissions                              []string
}

// Use the same lock as direct role writers. Check the exact authenticated link
// in a fresh snapshot after any lock wait, before disclosing or changing data.
func authorized(ctx context.Context, db *pgxpool.Pool, actor identity.Subject, run func(*accessdb.Queries, []string) error) error {
	return pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := accessdb.New(tx)
		if err := q.LockPolicy(ctx); err != nil {
			return err
		}
		a, err := q.Administrator(ctx, accessdb.AdministratorParams{ID: actor.EmployeeID, Issuer: actor.Issuer, Subject: actor.Subject})
		if errors.Is(err, pgx.ErrNoRows) {
			return identity.ErrForbidden
		}
		if err != nil {
			return err
		}
		if !a.Allowed {
			return identity.ErrForbidden
		}
		if !time.Now().Before(actor.ExpiresAt) || !identity.SessionCurrent(actor.AuthenticatedAt, a.AuthenticationCutoff) {
			return identity.ErrUnauthenticated
		}
		return run(q, a.Held)
	})
}

func Read(ctx context.Context, db *pgxpool.Pool, actor identity.Subject) (Directory, error) {
	var d Directory
	err := authorized(ctx, db, actor, func(q *accessdb.Queries, _ []string) error {
		var err error
		if d.Users, err = q.Users(ctx); err != nil {
			return err
		}
		if d.Roles, err = q.Roles(ctx); err != nil {
			return err
		}
		if d.Assignments, err = q.Assignments(ctx); err != nil {
			return err
		}
		d.Permissions, err = q.Permissions(ctx)
		return err
	})
	return d, err
}

func Apply(ctx context.Context, db *pgxpool.Pool, actor identity.Subject, c Change) error {
	err := authorized(ctx, db, actor, func(q *accessdb.Queries, held []string) error {
		if err := q.StartAudit(ctx); err != nil {
			return err
		}
		if err := c.apply(ctx, q, actor, held); err != nil {
			return err
		}
		kind, id := "user", c.UserID
		if id == 0 {
			kind, id = "role", c.RoleID
		}
		return q.RecordChange(ctx, accessdb.RecordChangeParams{
			ActorID: pgtype.Int8{Int64: actor.EmployeeID, Valid: true}, Action: c.Action, TargetType: kind,
			TargetID: strconv.FormatInt(id, 10), RoleID: c.RoleID,
		})
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return ErrConflict
		case "23503", "23514", "22021":
			return ErrInvalid
		}
	}
	return err
}

func changed(count int64, err error) error {
	if err == nil && count != 1 {
		return ErrConflict
	}
	return err
}

func (c *Change) apply(ctx context.Context, q *accessdb.Queries, actor identity.Subject, held []string) error {
	switch c.Action {
	case "create_user":
		address, err := mail.ParseAddress(c.Email)
		if err != nil || address.Address != c.Email || strings.TrimSpace(c.Name) == "" || c.Subject == "" || strings.TrimSpace(c.Subject) != c.Subject {
			return ErrInvalid
		}
		c.UserID, err = q.CreateUser(ctx, accessdb.CreateUserParams{Name: c.Name, Email: c.Email})
		if err != nil {
			return err
		}
		return q.Link(ctx, accessdb.LinkParams{UserID: c.UserID, Issuer: actor.Issuer, Subject: c.Subject})
	case "activate", "deactivate":
		if c.UserID == actor.EmployeeID {
			return identity.ErrForbidden
		}
		p := accessdb.SetStatusParams{ID: c.UserID, Version: c.Version, Previous: "active", NewStatus: "inactive"}
		if c.Action == "activate" {
			p.Previous, p.NewStatus = p.NewStatus, p.Previous
		}
		return changed(q.SetStatus(ctx, p))
	case "assign", "revoke", "edit_role", "create_role":
		return c.role(ctx, q, actor.EmployeeID, held)
	default:
		return ErrInvalid
	}
}

func (c *Change) role(ctx context.Context, q *accessdb.Queries, actor int64, held []string) error {
	var current accessdb.CurrentRoleRow
	var err error
	if c.Action != "create_role" {
		current, err = q.CurrentRole(ctx, accessdb.CurrentRoleParams{Actor: actor, RoleID: c.RoleID, Version: c.Version})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
	}
	switch c.Action {
	case "revoke":
		var assignment pgtype.UUID
		if err := assignment.Scan(c.Assignment); err != nil || assignment.String() != c.Assignment {
			return ErrInvalid
		}
		return changed(q.Revoke(ctx, accessdb.RevokeParams{UserID: c.UserID, RoleID: c.RoleID, AssignmentID: assignment}))
	case "assign":
		if actor == c.UserID || !containsAll(held, current.Permissions) {
			return identity.ErrForbidden
		}
		return changed(q.Assign(ctx, accessdb.AssignParams{RoleID: c.RoleID, UserID: c.UserID}))
	}
	if strings.TrimSpace(c.Name) == "" || c.Permissions == nil {
		return ErrInvalid
	}
	if current.Shared && !containsAll(current.Permissions, c.Permissions) {
		return identity.ErrForbidden
	}
	registered, err := q.Permissions(ctx)
	if err != nil {
		return err
	}
	for i, p := range c.Permissions {
		if !slices.Contains(registered, p) || slices.Contains(c.Permissions[:i], p) {
			return ErrInvalid
		}
		if !slices.Contains(held, p) {
			return identity.ErrForbidden
		}
	}
	if c.Action == "create_role" {
		c.RoleID, err = q.CreateRole(ctx, c.Name)
	} else {
		if err = q.EditRole(ctx, accessdb.EditRoleParams{ID: c.RoleID, Name: c.Name}); err == nil {
			err = q.ClearPermissions(ctx, c.RoleID)
		}
	}
	if err != nil {
		return err
	}
	return q.GrantPermissions(ctx, accessdb.GrantPermissionsParams{RoleID: c.RoleID, Permissions: c.Permissions})
}

func containsAll(held, requested []string) bool {
	for _, p := range requested {
		if !slices.Contains(held, p) {
			return false
		}
	}
	return true
}
