// Package provision implements the reviewed host-only transition from legacy grants.
// An HTTP handler or automatic sign-in must never invoke these operations.
package provision

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision/provisiondb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	Bootstrap     = "bootstrap"
	Adopt         = "adopt"
	RecoveryAdmin = "recovery_admin"
	Link          = "link"
	Migrate       = "migrate"
)

var (
	ErrDenied         = errors.New("identity provisioning denied")
	approvalReference = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
)

// Request identifies a reviewed mapping. Approval references the host operator's
// out-of-band owner authorization. Only the verifier can supply Approver.
type Request struct {
	SeedRole        string           `json:"seed_role"`
	Action          string           `json:"action"`
	Issuer          string           `json:"issuer"`
	Subject         string           `json:"subject"`
	UserID          int64            `json:"user_id"`
	Name            string           `json:"name"`
	Email           string           `json:"email"`
	Approval        string           `json:"approval"`
	ApproverID      int64            `json:"approver_id"`
	Approver        identity.Subject `json:"-"`
	PreviousIssuer  string           `json:"previous_issuer"`
	PreviousSubject string           `json:"previous_subject"`
}

// Fresh checks the signed session expiry and the separate authentication age.
// Refreshing a session token must never extend the five-minute proof window.
func Fresh(s identity.Subject, now time.Time) bool {
	return !s.AuthenticatedAt.IsZero() && !s.AuthenticatedAt.After(now) &&
		now.Before(s.AuthenticatedAt.Add(5*time.Minute)) && now.Before(s.ExpiresAt)
}

func (r Request) freshProofs(verified identity.Subject) bool {
	now := time.Now()
	return Fresh(verified, now) && (r.Action == Bootstrap || r.Action == Adopt || Fresh(r.Approver, now))
}

// Track the actual effects separately from the caller's requested grant.
// A host retry may find both the identity and the assignment already present.
type operation struct {
	Request
	roleID   int64
	linked   bool
	assigned bool
}

// Apply requires independently verified, fresh proof of the designated identity.
// It returns the permanent employee ID only after the decision commits.
func Apply(ctx context.Context, db *pgxpool.Pool, req Request, verified identity.Subject) (int64, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, failure("begin", err)
	}
	q := provisiondb.New(tx)
	op := operation{Request: req}
	id, err := op.apply(ctx, q, verified)
	if err == nil {
		decision := provisiondb.RecordDecisionParams{
			Action: req.Action, Target: strconv.FormatInt(id, 10), Actor: req.ApproverID,
			Outcome: "success", Reason: "approved", Approval: req.Approval,
			RoleID: op.roleID, LinkCreated: op.linked, Assigned: op.assigned,
		}
		if req.Action == Link && !op.linked && !op.assigned {
			decision.Outcome, decision.Reason = "unchanged", "already_applied"
		}
		err = q.RecordDecision(ctx, decision)
	}
	if err == nil && !req.freshProofs(verified) {
		err = ErrDenied
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		rollbackErr := tx.Rollback(cleanup)
		cancel()
		rejection := req.reject(ctx, db, "apply", err)
		if rollbackErr != nil {
			return 0, errors.Join(failure("rollback", rollbackErr), rejection)
		}
		return 0, rejection
	}
	if err := tx.Commit(ctx); err != nil {
		if database.CommitRejected(err) {
			return 0, req.reject(ctx, db, "commit", err)
		}
		// A lost reply may leave a committed grant and success audit.
		return 0, failure("commit; reconcile before retry", err)
	}
	return id, nil
}

func failure(step string, err error) error {
	return fmt.Errorf("provisioning %s: %s", step, database.FailureKind(err))
}

func (r Request) reject(ctx context.Context, db *pgxpool.Pool, step string, cause error) error {
	// Rollback may have exhausted its deadline or closed the connection.
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	decision := provisiondb.RecordDecisionParams{Action: "provision", Outcome: "denied", Reason: "invalid_request", Target: "unresolved"}
	if r.Action == Bootstrap || r.Action == Adopt || r.Action == RecoveryAdmin || r.Action == Link || r.Action == Migrate {
		decision.Action = r.Action
	}
	if r.UserID > 0 {
		decision.Target = strconv.FormatInt(r.UserID, 10)
	}
	if approvalReference.MatchString(r.Approval) {
		decision.Approval = r.Approval
	}
	if !errors.Is(cause, ErrDenied) {
		decision.Outcome, decision.Reason = "failed", "database_error"
		cause = failure(step, cause)
	}
	if err := provisiondb.New(db).RecordDecision(audit, decision); err != nil {
		return failure("record refusal", err)
	}
	return cause
}

func (r *operation) apply(ctx context.Context, q *provisiondb.Queries, verified identity.Subject) (int64, error) {
	if !approvalReference.MatchString(r.Approval) || r.UserID < 0 ||
		strings.TrimSpace(r.Issuer) == "" || strings.TrimSpace(r.Subject) == "" ||
		verified.Issuer != r.Issuer || verified.Subject != r.Subject {
		return 0, ErrDenied
	}
	if err := q.LockProvisioning(ctx); err != nil {
		return 0, err
	}
	if !r.freshProofs(verified) {
		return 0, ErrDenied
	}
	if err := q.StartCorrelation(ctx); err != nil {
		return 0, err
	}
	state, err := q.PolicyState(ctx)
	if err != nil {
		return 0, err
	}
	grants, err := q.PairGrants(ctx, provisiondb.PairGrantsParams{Issuer: r.Issuer, Subject: r.Subject})
	if err != nil {
		return 0, err
	}
	if r.Action != Link && r.SeedRole != "" || r.Action != Migrate && (r.PreviousIssuer != "" || r.PreviousSubject != "") {
		return 0, ErrDenied
	}
	switch r.Action {
	case Bootstrap, Adopt:
		return r.activate(ctx, q, verified.AuthenticatedAt, state, grants)
	case Link, Migrate, RecoveryAdmin:
		if !state.Sealed || !state.Activated {
			return 0, ErrDenied
		}
		if err := r.checkApprover(ctx, q); err != nil {
			return 0, err
		}
	default:
		return 0, ErrDenied
	}
	if r.Action == Migrate {
		if grants.Assigned || r.UserID <= 0 || r.PreviousIssuer == "" || r.PreviousSubject == "" {
			return 0, ErrDenied
		}
		return r.move(ctx, q, verified.AuthenticatedAt)
	}
	if r.Action == RecoveryAdmin {
		allowed, err := q.InitialRecovery(ctx)
		if err != nil {
			return 0, err
		}
		if !allowed.Bool || r.UserID != 0 {
			return 0, ErrDenied
		}
		id, err := r.link(ctx, q, verified.AuthenticatedAt)
		if err != nil {
			return 0, err
		}
		return id, r.assign(ctx, q, id, 3)
	}
	if !grants.Assigned {
		return 0, ErrDenied
	}
	id, err := r.link(ctx, q, verified.AuthenticatedAt)
	if err != nil || r.SeedRole == "" {
		return id, err
	}
	// Seed identifiers are migration constants, never role-name checks.
	switch {
	case r.SeedRole == "standard":
		return id, r.assign(ctx, q, id, 1)
	case r.SeedRole == "maintainer" && grants.Maintainer:
		return id, r.assign(ctx, q, id, 2)
	case r.SeedRole == "admin" && grants.Admin:
		return id, r.assign(ctx, q, id, 3)
	default:
		return 0, ErrDenied
	}
}

// A sealed installation must adopt an already linked, active administrator.
// Only fresh bootstrap can create an employee, a link or a seal here.
func (r *operation) activate(ctx context.Context, q *provisiondb.Queries, authenticated time.Time, state provisiondb.PolicyStateRow, grants provisiondb.PairGrantsRow) (int64, error) {
	if state.Activated || state.Assigned || r.ApproverID != 0 || state.Sealed != (r.Action == Adopt) {
		return 0, ErrDenied
	}
	if r.Action == Adopt {
		if !grants.Admin || r.UserID <= 0 {
			return 0, ErrDenied
		}
		user, err := q.LinkedUser(ctx, provisiondb.LinkedUserParams{Issuer: r.Issuer, Subject: r.Subject})
		if err != nil {
			return 0, lookupError(err)
		}
		if user.ID != r.UserID {
			return 0, ErrDenied
		}
	} else if grants.AnyAdmin && !grants.Admin {
		return 0, ErrDenied
	}
	id, err := r.link(ctx, q, authenticated)
	if err != nil {
		return 0, err
	}
	if err := r.assign(ctx, q, id, 3); err != nil {
		return 0, err
	}
	if !state.Sealed {
		if err := q.SealBootstrap(ctx, id); err != nil {
			return 0, err
		}
	}
	return id, q.ActivatePolicy(ctx)
}

func (r *operation) assign(ctx context.Context, q *provisiondb.Queries, id, roleID int64) error {
	ok, err := q.CanSeed(ctx, provisiondb.CanSeedParams{UserID: id, RoleID: roleID, ApproverID: r.ApproverID})
	if err != nil {
		return err
	}
	if !ok {
		return ErrDenied
	}
	rows, err := q.AssignSeed(ctx, provisiondb.AssignSeedParams{UserID: id, RoleID: roleID})
	r.roleID, r.assigned = roleID, rows == 1
	return err
}

func (r Request) checkApprover(ctx context.Context, q *provisiondb.Queries) error {
	a := r.Approver
	if r.ApproverID <= 0 || r.ApproverID == r.UserID ||
		(a.Issuer == r.Issuer && a.Subject == r.Subject) {
		return ErrDenied
	}
	user, err := q.LinkedUser(ctx, provisiondb.LinkedUserParams{Issuer: a.Issuer, Subject: a.Subject})
	if err != nil {
		return lookupError(err)
	}
	if user.ID != r.ApproverID || !user.Active.Bool || !identity.SessionCurrent(a.AuthenticatedAt, user.AuthenticationCutoff) {
		return ErrDenied
	}
	admin, err := q.FullAdministrator(ctx, user.ID)
	if err != nil {
		return err
	}
	if !admin {
		return ErrDenied
	}
	return nil
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDenied
	}
	return err
}

// Never find a user by contact details. Check them only on a retry of the
// same exact provider pair, where the original request allocated the ID.
func (r *operation) link(ctx context.Context, q *provisiondb.Queries, authenticated time.Time) (int64, error) {
	pair := provisiondb.LinkedUserParams{Issuer: r.Issuer, Subject: r.Subject}
	user, err := q.LinkedUser(ctx, pair)
	if err == nil {
		if r.Action == Migrate || r.Action == RecoveryAdmin {
			return 0, ErrDenied
		}
		matches := r.UserID == user.ID || (r.UserID == 0 && user.Name == r.Name && user.Email == r.Email)
		if !matches || !user.Active.Bool || user.ID == r.ApproverID || !identity.SessionCurrent(authenticated, user.AuthenticationCutoff) {
			return 0, ErrDenied
		}
		return user.ID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}

	id := r.UserID
	if id == 0 {
		if strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Email) == "" {
			return 0, ErrDenied
		}
		id, err = q.CreateEmployee(ctx, provisiondb.CreateEmployeeParams{Name: r.Name, Email: r.Email})
		if err != nil {
			return 0, err
		}
	} else {
		cutoff, err := q.ActiveEmployee(ctx, id)
		if err != nil {
			return 0, lookupError(err)
		}
		if !identity.SessionCurrent(authenticated, cutoff) {
			return 0, ErrDenied
		}
	}
	err = q.AddIdentity(ctx, provisiondb.AddIdentityParams{Issuer: r.Issuer, Subject: r.Subject, UserID: id})
	r.linked = err == nil
	return id, err
}

func (r *operation) move(ctx context.Context, q *provisiondb.Queries, authenticated time.Time) (int64, error) {
	// Keep every legacy row intact. No previous binding, retired or active,
	// may be reused for the replacement identity.
	id, err := r.link(ctx, q, authenticated)
	if err != nil {
		return 0, err
	}
	// Check the replacement is resolvable before retiring the old pair.
	replacement, err := q.LinkedUser(ctx, provisiondb.LinkedUserParams{Issuer: r.Issuer, Subject: r.Subject})
	if err != nil {
		return 0, err
	}
	if !replacement.Active.Bool || replacement.ID != id {
		return 0, ErrDenied
	}
	retired, err := q.RetireIdentity(ctx, provisiondb.RetireIdentityParams{Issuer: r.PreviousIssuer, Subject: r.PreviousSubject, UserID: id})
	if err != nil {
		return 0, err
	}
	if retired != 1 {
		return 0, ErrDenied
	}
	// The retirement trigger advances the employee cutoff in this transaction.
	return id, nil
}
