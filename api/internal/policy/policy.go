// Package policy applies reviewed role and assignment changes in atlas.
package policy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/policy/policydb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	Create = "create_role"
	Edit   = "edit_role"
	Retire = "retire_role"
	Assign = "assign_role"
	Revoke = "revoke_role"
)

var (
	ErrInvalid  = errors.New("invalid policy request")
	ErrDenied   = errors.New("policy change denied")
	ErrConflict = errors.New("policy change conflicts with current state")
)

// Change uses the reviewed role version even on assignment, so a concurrent
// expansion of the role cannot silently expand a grant.
type Change struct {
	Action      string
	Key         string
	RoleID      int64
	Version     int64
	Name        string
	Permissions []string
	UserID      int64
	// Revoke binds the reviewed grant. Omit on other operations to preserve
	// the request hashes of existing policy receipts.
	AssignmentID string `json:",omitempty"`
}

// Result identifies the original committed decision on a retry.
type Result struct {
	RoleID      int64
	Version     int64
	OperationID string
}

// Apply requires a verified Atlas subject. Recheck that binding and all
// permissions after locking, even on retries. No provider claim grants access.
func Apply(ctx context.Context, db, denials *pgxpool.Pool, actor identity.Subject, req Change) (Result, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Result{}, req.failure(ctx, db, denials, actor, err)
	}
	res, err := req.apply(ctx, tx, actor)
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		rollback := tx.Rollback(cleanup)
		cancel()
		failure := req.failure(ctx, db, denials, actor, err)
		if rollback != nil {
			return Result{}, errors.Join(failure, fmt.Errorf("policy rollback: %s", database.FailureKind(rollback)))
		}
		return Result{}, failure
	}
	if err := tx.Commit(ctx); err != nil {
		if database.CommitRejected(err) {
			return Result{}, req.failure(ctx, db, denials, actor, err)
		}
		return Result{}, fmt.Errorf("policy commit uncertain, reconcile by operation key: %s", database.FailureKind(err))
	}
	return res, nil
}

func (r Change) apply(ctx context.Context, tx pgx.Tx, actor identity.Subject) (Result, error) {
	q := policydb.New(tx)
	if err := q.LockPolicy(ctx); err != nil {
		return Result{}, err
	}
	authority, err := q.CurrentActor(ctx, policydb.CurrentActorParams{Actor: actor.EmployeeID, Issuer: actor.Issuer, Subject: actor.Subject})
	if err != nil {
		return Result{}, err
	}
	if !time.Now().Before(actor.ExpiresAt) || !identity.SessionCurrent(actor.AuthenticatedAt, authority.AuthenticationCutoff) {
		return Result{}, identity.ErrUnauthenticated
	}
	if !authority.Authorized {
		return Result{}, ErrDenied
	}
	if !r.valid() {
		return Result{}, ErrInvalid
	}
	if r.Action == Assign && r.UserID == actor.EmployeeID {
		return Result{}, ErrDenied
	}
	key := sha256.Sum256([]byte(r.Key))
	data, err := json.Marshal(r)
	if err != nil {
		return Result{}, err
	}
	hash := sha256.Sum256(data)
	prior, err := q.Receipt(ctx, policydb.ReceiptParams{ActorID: actor.EmployeeID, KeyHash: key[:]})
	if err == nil {
		if !bytes.Equal(prior.RequestHash, hash[:]) {
			return Result{}, ErrConflict
		}
		return Result{prior.RoleID, prior.Version, prior.OperationID}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}

	op, err := q.StartOperation(ctx)
	if err != nil {
		return Result{}, err
	}
	before, err := r.current(ctx, q, actor.EmployeeID)
	if err != nil {
		return Result{}, err
	}
	if err := r.authorize(before, authority.Permissions); err != nil {
		return Result{}, err
	}
	if err := database.Approve(ctx, tx, database.Decision{Scope: "policy", Action: r.Action, Actor: actor.EmployeeID, Employee: r.UserID, Operation: op}); err != nil {
		return Result{}, err
	}
	id, err := r.write(ctx, q)
	if err != nil {
		return Result{}, err
	}
	r.RoleID = id
	after, err := r.current(ctx, q, actor.EmployeeID)
	if err != nil {
		return Result{}, err
	}
	decision := r.decision(actor)
	decision.Outcome, decision.Reason = "success", "approved"
	if decision.Prior, err = snapshot(before); err != nil {
		return Result{}, err
	}
	if decision.Following, err = snapshot(after); err != nil {
		return Result{}, err
	}
	if err := q.RecordDecision(ctx, decision); err != nil {
		return Result{}, err
	}
	err = q.SaveReceipt(ctx, policydb.SaveReceiptParams{ActorID: actor.EmployeeID, KeyHash: key[:], RequestHash: hash[:], RoleID: id, Version: after.Version})
	return Result{id, after.Version, op}, err
}

func (r Change) valid() bool {
	if strings.TrimSpace(r.Key) == "" || len(r.Key) > 128 || !utf8.ValidString(r.Key) {
		return false
	}
	if r.Action == Revoke {
		var id pgtype.UUID
		if err := id.Scan(r.AssignmentID); err != nil || id.String() != r.AssignmentID {
			return false
		}
	} else if r.AssignmentID != "" {
		return false
	}
	if r.Action != Create && (r.RoleID < 1 || r.Version < 1) {
		return false
	}
	switch r.Action {
	case Create, Edit:
		return (r.Action != Create || (r.RoleID == 0 && r.Version == 0)) && r.UserID == 0 && strings.TrimSpace(r.Name) != "" && utf8.ValidString(r.Name)
	case Assign, Revoke:
		return r.UserID > 0 && r.Name == "" && len(r.Permissions) == 0
	case Retire:
		return r.UserID == 0 && r.Name == "" && len(r.Permissions) == 0
	default:
		return false
	}
}

func (r Change) current(ctx context.Context, q *policydb.Queries, actor int64) (policydb.CurrentRoleRow, error) {
	if r.RoleID == 0 {
		return policydb.CurrentRoleRow{}, nil
	}
	return q.CurrentRole(ctx, policydb.CurrentRoleParams{Actor: actor, RoleID: r.RoleID, Target: r.UserID})
}

func (r Change) authorize(role policydb.CurrentRoleRow, held []string) error {
	if role.Version != r.Version {
		return ErrConflict
	}
	if role.Retired && r.Action != Revoke {
		return ErrDenied
	}
	grants := r.Permissions
	if r.Action == Assign {
		if role.AssignmentID != "" {
			return ErrConflict
		}
		grants = role.Permissions
	}
	for _, permission := range grants {
		if !slices.Contains(held, permission) || (role.Shared && r.Action == Edit && !slices.Contains(role.Permissions, permission)) {
			return ErrDenied
		}
	}
	return nil
}

func (r Change) write(ctx context.Context, q *policydb.Queries) (int64, error) {
	id := r.RoleID
	var err error
	switch r.Action {
	case Assign, Revoke:
		var changed int64
		if r.Action == Assign {
			changed, err = q.AssignRole(ctx, policydb.AssignRoleParams{UserID: r.UserID, RoleID: id})
		} else {
			changed, err = q.RevokeRole(ctx, policydb.RevokeRoleParams{UserID: r.UserID, RoleID: id, AssignmentID: r.AssignmentID})
			if err == nil && changed == 0 {
				return 0, ErrConflict
			}
		}
		if err == nil && changed != 1 {
			return 0, ErrDenied
		}
		return id, err
	case Create:
		id, err = q.CreateRole(ctx, r.Name)
	case Edit, Retire:
		err = q.UpdateRole(ctx, policydb.UpdateRoleParams{RoleID: id, NewName: r.Name, Retire: r.Action == Retire})
	default:
		return 0, ErrDenied
	}
	if err != nil || r.Action == Retire {
		return id, err
	}
	if r.Action == Edit {
		if err := q.DropPermissions(ctx, policydb.DropPermissionsParams{RoleID: id, Desired: r.Permissions}); err != nil {
			return 0, err
		}
	}
	return id, q.AddPermissions(ctx, policydb.AddPermissionsParams{RoleID: id, Desired: r.Permissions})
}

func snapshot(row policydb.CurrentRoleRow) ([]byte, error) {
	if row.Version == 0 {
		return nil, nil
	}
	return json.Marshal(map[string]any{"version": row.Version, "retired": row.Retired, "permissions": row.Permissions, "assigned": row.AssignmentID != "", "assignment_id": row.AssignmentID})
}

func (r Change) decision(actor identity.Subject) policydb.RecordDecisionParams {
	d := policydb.RecordDecisionParams{
		Actor: actor.EmployeeID, Issuer: actor.Issuer, Subject: actor.Subject, UserID: r.UserID,
		Target: strconv.FormatInt(r.RoleID, 10), Action: "policy_change",
	}
	switch r.Action {
	case Create, Edit, Retire, Assign, Revoke:
		d.Action = r.Action
	}
	return d
}

func (r Change) failure(ctx context.Context, db, denials *pgxpool.Pool, actor identity.Subject, cause error) error {
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	d := r.decision(actor)
	var pg *pgconn.PgError
	errors.As(cause, &pg)
	switch {
	case errors.Is(cause, identity.ErrUnauthenticated):
		d.Outcome, d.Reason = "denied", "invalid_session"
	case errors.Is(cause, ErrInvalid):
		d.Outcome, d.Reason = "denied", "invalid_request"
	case errors.Is(cause, ErrConflict), pg != nil && pg.Code == "23505":
		cause = ErrConflict
		d.Outcome, d.Reason = "denied", "conflict"
	case errors.Is(cause, ErrDenied), errors.Is(cause, pgx.ErrNoRows), pg != nil && pg.ConstraintName == "retain_full_admin":
		cause = ErrDenied
		d.Outcome, d.Reason = "denied", "policy_denied"
	default:
		cause = fmt.Errorf("policy change: %s", database.FailureKind(cause))
		d.Outcome, d.Reason = "failed", "database_error"
	}
	if d.Outcome == "denied" {
		if err := policydb.New(denials).DenyPolicy(audit, policydb.DenyPolicyParams{
			Actor: d.Actor, Issuer: d.Issuer, Subject: d.Subject, RoleID: r.RoleID,
			UserID: d.UserID, Action: d.Action, Reason: d.Reason,
		}); err != nil {
			return fmt.Errorf("record policy denial: %s", database.FailureKind(err))
		}
		return cause
	}
	if err := database.WithApproval(audit, db, database.Decision{Scope: "audit"}, func(tx pgx.Tx) error { return policydb.New(tx).RecordDecision(audit, d) }); err != nil {
		return fmt.Errorf("record policy failure: %s", database.FailureKind(err))
	}
	return cause
}
