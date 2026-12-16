// Package iamread projects administrative data after HTTP authorization.
// No read operation returns raw audit documents or provider responses.
package iamread

import (
	"context"
	"slices"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamread/iamreaddb"
	"github.com/jackc/pgx/v5/pgxpool"
)

type (
	Employee   = iamreaddb.EmployeesRow
	Role       = iamreaddb.RolesRow
	Permission = iamreaddb.AtlasAuthPermission
	Link       = iamreaddb.LinksRow
	Enrollment = iamreaddb.EnrollmentsRow
	Assignment = iamreaddb.AssignmentsRow
	Event      = iamreaddb.AuditRow
)

type Access struct {
	Permissions []string     `json:"permissions"`
	Assignments []Assignment `json:"assignments"`
}

func Employees(ctx context.Context, db *pgxpool.Pool, after int64) ([]Employee, error) {
	return iamreaddb.New(db).Employees(ctx, after)
}

func Roles(ctx context.Context, db *pgxpool.Pool, after int64) ([]Role, error) {
	return iamreaddb.New(db).Roles(ctx, after)
}

func Permissions(ctx context.Context, db *pgxpool.Pool) ([]Permission, error) {
	return iamreaddb.New(db).Permissions(ctx)
}

func Links(ctx context.Context, db *pgxpool.Pool, userID int64) ([]Link, error) {
	return iamreaddb.New(db).Links(ctx, userID)
}

func Enrollments(ctx context.Context, db *pgxpool.Pool, userID int64) ([]Enrollment, error) {
	return iamreaddb.New(db).Enrollments(ctx, userID)
}

func Audit(ctx context.Context, db *pgxpool.Pool, before int64) ([]Event, error) {
	return iamreaddb.New(db).Audit(ctx, before)
}

// Effective returns grants usable with a fresh session. Build the union from
// the same snapshot as its contributors so a concurrent edit cannot skew it.
func Effective(ctx context.Context, db *pgxpool.Pool, userID int64) (Access, error) {
	assignments, err := iamreaddb.New(db).Assignments(ctx, userID)
	if err != nil {
		return Access{}, err
	}
	permissions := make([]string, 0)
	for _, a := range assignments {
		permissions = append(permissions, a.Permissions...)
	}
	slices.Sort(permissions)
	return Access{Permissions: slices.Compact(permissions), Assignments: assignments}, nil
}
