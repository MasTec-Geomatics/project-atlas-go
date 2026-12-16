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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	Bootstrap = "bootstrap"
	Link      = "link"
	Migrate   = "migrate"
)

var (
	ErrDenied         = errors.New("identity provisioning denied")
	approvalReference = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
)

// Request identifies a reviewed mapping. Approval references the host operator's
// out-of-band owner authorization. Only the verifier can supply Approver.
type Request struct {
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
	return Fresh(verified, now) && (r.Action == Bootstrap || Fresh(r.Approver, now))
}

// Apply requires independently verified, fresh proof of the designated identity.
// It returns the permanent employee ID only after the decision commits.
func Apply(ctx context.Context, db *pgxpool.Pool, req Request, verified identity.Subject) (int64, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, failure("begin", err)
	}
	q := provisiondb.New(tx)
	id, err := req.apply(ctx, q, verified)
	if err == nil {
		err = q.RecordDecision(ctx, provisiondb.RecordDecisionParams{
			Action: req.Action, Target: strconv.FormatInt(id, 10), Actor: req.ApproverID,
			Outcome: "success", Reason: "approved", Approval: req.Approval,
		})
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
		if commitRejected(err) {
			return 0, req.reject(ctx, db, "commit", err)
		}
		// A lost reply may leave a committed grant and success audit.
		return 0, failure("commit; reconcile before retry", err)
	}
	return id, nil
}

// Only classify a known unsent COMMIT, explicit rollback or definitive
// server rejection as failed. A timeout alone says nothing about delivery.
func commitRejected(err error) bool {
	if pgconn.SafeToRetry(err) || errors.Is(err, pgx.ErrTxCommitRollback) {
		return true
	}
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.SeverityUnlocalized == "ERROR" &&
		(strings.HasPrefix(pg.Code, "23") || pg.Code == "40001" || pg.Code == "40P01")
}

func failure(step string, err error) error {
	return fmt.Errorf("provisioning %s: %s", step, database.FailureKind(err))
}

func (r Request) reject(ctx context.Context, db *pgxpool.Pool, step string, cause error) error {
	// Rollback may have exhausted its deadline or closed the connection.
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	decision := provisiondb.RecordDecisionParams{Action: "provision", Outcome: "denied", Reason: "invalid_request", Target: "unresolved"}
	if r.Action == Bootstrap || r.Action == Link || r.Action == Migrate {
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

func (r Request) apply(ctx context.Context, q *provisiondb.Queries, verified identity.Subject) (int64, error) {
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
	sealed, err := q.BootstrapSealed(ctx)
	if err != nil {
		return 0, err
	}
	if r.Action == Bootstrap {
		if sealed || r.ApproverID != 0 {
			return 0, ErrDenied
		}
	} else {
		if !sealed || (r.Action != Link && r.Action != Migrate) {
			return 0, ErrDenied
		}
		if err := r.checkApprover(ctx, q); err != nil {
			return 0, err
		}
	}

	grants, err := q.PairGrants(ctx, provisiondb.PairGrantsParams{Issuer: r.Issuer, Subject: r.Subject})
	if err != nil {
		return 0, err
	}
	if r.Action == Migrate {
		if grants.Assigned || r.UserID <= 0 || r.PreviousIssuer == "" || r.PreviousSubject == "" {
			return 0, ErrDenied
		}
		return r.move(ctx, q, verified.AuthenticatedAt)
	}
	if r.PreviousIssuer != "" || r.PreviousSubject != "" ||
		(r.Action == Link && !grants.Assigned) ||
		(r.Action == Bootstrap && grants.AnyAdmin && !grants.Admin) {
		return 0, ErrDenied
	}
	id, err := r.link(ctx, q, verified.AuthenticatedAt)
	if err != nil || r.Action == Link {
		return id, err
	}
	if err := q.EnsureAdministrator(ctx, provisiondb.EnsureAdministratorParams{Issuer: r.Issuer, Subject: r.Subject}); err != nil {
		return 0, err
	}
	return id, q.SealBootstrap(ctx, id)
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
	if user.ID != r.ApproverID || !user.Active.Bool || !current(a.AuthenticatedAt, user.AuthenticationCutoff) {
		return ErrDenied
	}
	roles, err := q.PairGrants(ctx, provisiondb.PairGrantsParams{Issuer: a.Issuer, Subject: a.Subject})
	if err != nil {
		return err
	}
	if !roles.Admin {
		return ErrDenied
	}
	return nil
}

func current(authenticated time.Time, cutoff pgtype.Timestamptz) bool {
	return !cutoff.Valid || !authenticated.Before(cutoff.Time)
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDenied
	}
	return err
}

// Never find a user by contact details. Check them only on a retry of the
// same exact provider pair, where the original request allocated the ID.
func (r Request) link(ctx context.Context, q *provisiondb.Queries, authenticated time.Time) (int64, error) {
	pair := provisiondb.LinkedUserParams{Issuer: r.Issuer, Subject: r.Subject}
	user, err := q.LinkedUser(ctx, pair)
	if err == nil {
		if r.Action == Migrate {
			return 0, ErrDenied
		}
		matches := r.UserID == user.ID || (r.UserID == 0 && user.Name == r.Name && user.Email == r.Email)
		if !matches || !user.Active.Bool || user.ID == r.ApproverID || !current(authenticated, user.AuthenticationCutoff) {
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
		if !current(authenticated, cutoff) {
			return 0, ErrDenied
		}
	}
	return id, q.AddIdentity(ctx, provisiondb.AddIdentityParams{Issuer: r.Issuer, Subject: r.Subject, UserID: id})
}

func (r Request) move(ctx context.Context, q *provisiondb.Queries, authenticated time.Time) (int64, error) {
	// Keep every legacy row intact. No previous binding, retired or active,
	// may be reused for the replacement identity.
	id, err := r.link(ctx, q, authenticated)
	if err != nil {
		return 0, err
	}
	copied, err := q.CopyGrants(ctx, provisiondb.CopyGrantsParams{
		OldIssuer: r.PreviousIssuer, OldSubject: r.PreviousSubject, NewIssuer: r.Issuer, NewSubject: r.Subject,
	})
	if err != nil {
		return 0, err
	}
	if copied == 0 {
		return 0, ErrDenied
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
	return id, q.AdvanceCutoff(ctx, id)
}
