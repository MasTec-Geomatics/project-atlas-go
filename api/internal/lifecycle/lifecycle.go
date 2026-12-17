// Package lifecycle coordinates employee and identity changes in Atlas.
package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle/lifecycledb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalid  = errors.New("invalid lifecycle request")
	ErrDenied   = errors.New("employee change denied")
	ErrConflict = errors.New("employee change conflicts with current state")
)

type Change struct {
	Action, Key, Name, Email, Issuer, Subject, EnrollmentID string
	UserID, Version, LinkID                                 int64
}

type Result struct {
	UserID, Version                  int64
	OperationID, EnrollmentID, State string
}

type operation struct {
	Change
	actor            identity.Subject
	key              lifecycledb.ReceiptParams
	requestedBy      int64
	replay, verified bool
	accounts         []lifecycledb.AccountsRow
}

// Apply accepts only a verified subject. The invited subject authenticates
// before having an employee ID. All other actors must be linked.
func Apply(ctx context.Context, db *pgxpool.Pool, provider Provider, actor identity.Subject, req Change) (Result, error) {
	if db == nil {
		return Result{}, identity.ErrUnavailable
	}
	op := operation{Change: req, actor: actor}
	q := lifecycledb.New(db)
	if err := op.prepare(ctx, q, provider); err != nil {
		return Result{}, op.failure(ctx, db, err)
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Result{}, op.failure(ctx, db, err)
	}
	res, err := op.apply(ctx, tx, provider)
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		rollback := tx.Rollback(cleanup)
		cancel()
		failure := op.failure(ctx, db, err)
		if rollback != nil {
			return Result{}, errors.Join(failure, fmt.Errorf("lifecycle rollback: %s", database.FailureKind(rollback)))
		}
		return Result{}, failure
	}
	if err := tx.Commit(ctx); err != nil {
		if database.CommitRejected(err) {
			return Result{}, op.failure(ctx, db, err)
		}
		return Result{}, fmt.Errorf("employee commit uncertain, reconcile by operation key: %s", database.FailureKind(err))
	}
	// Never hold the shared policy lock over a network request. An interrupted
	// delivery leaves its committed receipt and observable intent intact.
	switch req.Action {
	case "invite":
		if res.State == "pending" || res.State == Ambiguous {
			return op.deliver(ctx, db, provider, res)
		}
	case "deactivate":
		if !op.replay {
			if err := op.revoke(ctx, db, provider, res); err != nil {
				return Result{}, err
			}
		}
	}
	return res, nil
}

func (op *operation) prepare(ctx context.Context, q *lifecycledb.Queries, provider Provider) error {
	if !present(op.actor.Issuer) || !present(op.actor.Subject) || !time.Now().Before(op.actor.ExpiresAt) {
		return identity.ErrUnauthenticated
	}
	if !op.valid() {
		return ErrInvalid
	}
	scope := []byte(strconv.FormatInt(op.actor.EmployeeID, 10))
	if op.Action == "prove" {
		if !provision.Fresh(op.actor, time.Now()) {
			return identity.ErrUnauthenticated
		}
		data, err := json.Marshal([]string{op.actor.Issuer, op.actor.Subject})
		if err != nil {
			return err
		}
		scope = data
		if err := op.verifyInvitation(ctx, q, provider); err != nil {
			return err
		}
	}
	actor := sha256.Sum256(scope)
	key := sha256.Sum256([]byte(op.Key))
	op.key = lifecycledb.ReceiptParams{ActorScope: actor[:], KeyHash: key[:]}
	return nil
}

func present(value string) bool {
	return utf8.ValidString(value) && strings.TrimSpace(value) != "" && !strings.ContainsRune(value, 0)
}

func (r Change) valid() bool {
	if !present(r.Key) || len(r.Key) > 128 {
		return false
	}
	if r.Action == "prove" || r.Action == "confirm" {
		var id pgtype.UUID
		if id.Scan(r.EnrollmentID) != nil || !strings.EqualFold(id.String(), r.EnrollmentID) {
			return false
		}
	} else if r.EnrollmentID != "" {
		return false
	}
	if r.Action == "create_employee" || r.Action == "prove" {
		if r.UserID != 0 || r.Version != 0 {
			return false
		}
	} else if r.UserID <= 0 || r.Version <= 0 {
		return false
	}
	if r.Action == "recover" || r.Action == "unlink" {
		if r.LinkID <= 0 {
			return false
		}
	} else if r.LinkID != 0 {
		return false
	}
	if r.Action == "create_employee" || r.Action == "edit_employee" {
		return present(r.Name) && present(r.Email) && r.Issuer == "" && r.Subject == ""
	}
	if r.Name != "" || r.Email != "" {
		return false
	}
	switch r.Action {
	case "invite", "link", "recover":
		return present(r.Issuer) && (present(r.Subject) || (r.Action == "invite" && r.Subject == ""))
	case "prove", "confirm", "unlink", "deactivate", "reactivate":
		return r.Issuer == "" && r.Subject == ""
	}
	return false
}

func (op *operation) authorize(ctx context.Context, q *lifecycledb.Queries) error {
	if !time.Now().Before(op.actor.ExpiresAt) {
		return identity.ErrUnauthenticated
	}
	if op.Action == "prove" {
		if !provision.Fresh(op.actor, time.Now()) {
			return identity.ErrUnauthenticated
		}
		return nil
	}
	actor, err := q.Authority(ctx, lifecycledb.AuthorityParams{Actor: op.actor.EmployeeID, Issuer: op.actor.Issuer, Subject: op.actor.Subject})
	if err != nil {
		return err
	}
	if !identity.SessionCurrent(op.actor.AuthenticatedAt, actor.AuthenticationCutoff) {
		return identity.ErrUnauthenticated
	}
	if !actor.Authorized || op.actor.EmployeeID == op.UserID {
		return ErrDenied
	}
	return nil
}

func (op *operation) apply(ctx context.Context, tx pgx.Tx, provider Provider) (Result, error) {
	q := lifecycledb.New(tx)
	if err := q.LockPolicy(ctx); err != nil {
		return Result{}, err
	}
	if err := op.authorize(ctx, q); err != nil {
		return Result{}, err
	}
	data, err := json.Marshal(op.Change)
	if err != nil {
		return Result{}, err
	}
	hash := sha256.Sum256(data)
	old, err := q.Receipt(ctx, op.key)
	if err == nil {
		if !bytes.Equal(old.RequestHash, hash[:]) {
			return Result{}, ErrConflict
		}
		op.replay = true
		return fromReceipt(old), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}

	operationID, err := q.StartOperation(ctx)
	if err != nil {
		return Result{}, err
	}
	var challenge lifecycledb.CurrentEnrollmentRow
	if op.Action == "prove" || op.Action == "confirm" {
		challenge, err = q.CurrentEnrollment(ctx, op.EnrollmentID)
		if err != nil {
			return Result{}, err
		}
		if op.Action == "prove" {
			op.UserID = challenge.UserID
		}
		if challenge.UserID != op.UserID || !challenge.RequesterAuthorized {
			return Result{}, ErrDenied
		}
		op.requestedBy = challenge.RequestedBy
	}
	var before lifecycledb.EmployeeRow
	if op.Action != "create_employee" {
		before, err = q.Employee(ctx, op.UserID)
		if err != nil {
			return Result{}, err
		}
		if op.Action != "prove" && op.Version != before.Version {
			return Result{}, ErrConflict
		}
	}
	if err := database.Approve(ctx, tx, database.Decision{Scope: "lifecycle", Action: op.Action, Actor: op.actor.EmployeeID, Employee: op.UserID, Operation: operationID}); err != nil {
		return Result{}, err
	}
	state, err := op.write(ctx, q, provider, before, challenge)
	if err != nil {
		return Result{}, err
	}
	after, err := q.Employee(ctx, op.UserID)
	if err != nil {
		return Result{}, err
	}
	if !time.Now().Before(op.actor.ExpiresAt) {
		return Result{}, identity.ErrUnauthenticated
	}
	decision := op.decision()
	decision.Outcome, decision.Reason = "success", "approved"
	decision.VerifiedProof = op.Action == "prove"
	if decision.Prior, err = snapshot(before, challenge.State); err != nil {
		return Result{}, err
	}
	if decision.Following, err = snapshot(after, state); err != nil {
		return Result{}, err
	}
	if err := q.RecordDecision(ctx, decision); err != nil {
		return Result{}, err
	}
	err = q.SaveReceipt(ctx, lifecycledb.SaveReceiptParams{ActorScope: op.key.ActorScope, KeyHash: op.key.KeyHash, RequestHash: hash[:], UserID: op.UserID, Version: after.Version, Enrollment: op.EnrollmentID, State: state})
	return Result{op.UserID, after.Version, operationID, op.EnrollmentID, state}, err
}

func fromReceipt(row lifecycledb.ReceiptRow) Result {
	return Result{row.UserID, row.Version, row.OperationID, row.EnrollmentID, row.State}
}

func (op *operation) write(ctx context.Context, q *lifecycledb.Queries, provider Provider, user lifecycledb.EmployeeRow, e lifecycledb.CurrentEnrollmentRow) (string, error) {
	switch op.Action {
	case "create_employee":
		id, err := q.CreateEmployee(ctx, lifecycledb.CreateEmployeeParams{Name: op.Name, Email: op.Email})
		op.UserID = id
		return "pending", err
	case "edit_employee":
		return user.Status, q.EditEmployee(ctx, lifecycledb.EditEmployeeParams{ID: op.UserID, Name: op.Name, Email: op.Email})
	case "deactivate":
		if user.Status != "active" {
			return "", ErrDenied
		}
		accounts, err := q.Accounts(ctx, op.UserID)
		if err != nil {
			return "", err
		}
		op.accounts = accounts
		return "inactive", q.SetStatus(ctx, lifecycledb.SetStatusParams{ID: op.UserID, Status: "inactive"})
	case "reactivate":
		if user.Status != "inactive" {
			return "", ErrDenied
		}
		// A provider call may still be listing sessions. Never wait for it
		// while holding the shared policy lock.
		acquired, err := q.TryRevocationLock(ctx, op.UserID)
		if err != nil {
			return "", err
		}
		if !acquired {
			return "", ErrConflict
		}
		return "active", q.SetStatus(ctx, lifecycledb.SetStatusParams{ID: op.UserID, Status: "active"})
	case "prove":
		return op.prove(ctx, q, user, e)
	case "confirm":
		return op.confirm(ctx, q, user, e)
	default:
		return op.start(ctx, q, user, provider)
	}
}

func snapshot(row lifecycledb.EmployeeRow, state string) ([]byte, error) {
	if row.Version == 0 {
		return nil, nil
	}
	return json.Marshal(map[string]any{"version": row.Version, "status": row.Status, "state": state})
}

func (op *operation) decision() lifecycledb.RecordDecisionParams {
	d := lifecycledb.RecordDecisionParams{
		Actor: op.actor.EmployeeID, Issuer: op.actor.Issuer, Subject: op.actor.Subject,
		Target: "unresolved", Action: "lifecycle_change", RequestedBy: op.requestedBy,
	}
	if op.UserID > 0 {
		d.Target = strconv.FormatInt(op.UserID, 10)
	}
	switch op.Action {
	case "create_employee", "edit_employee", "invite", "link", "recover", "unlink", "prove", "confirm", "reactivate", "deactivate":
		d.Action = op.Action
	}
	return d
}

// ProofFailure records authentication failures before the challenge can be read.
func ProofFailure(ctx context.Context, db *pgxpool.Pool, cause error) error {
	if db == nil {
		return identity.ErrUnavailable
	}
	op := operation{Change: Change{Action: "prove"}}
	if !errors.Is(cause, identity.ErrUnauthenticated) {
		cause = identity.ErrUnavailable
	}
	return op.failure(ctx, db, cause)
}

func (op *operation) failure(ctx context.Context, db *pgxpool.Pool, cause error) error {
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	d := op.decision()
	var pg *pgconn.PgError
	errors.As(cause, &pg)
	switch {
	case errors.Is(cause, identity.ErrUnauthenticated):
		d.Outcome, d.Reason = "denied", "invalid_session"
	case errors.Is(cause, identity.ErrUnavailable):
		d.Outcome, d.Reason = "failed", "provider_error"
	case errors.Is(cause, ErrInvalid):
		d.Outcome, d.Reason = "denied", "invalid_request"
	case errors.Is(cause, ErrConflict), pg != nil && pg.Code == "23505":
		cause = ErrConflict
		d.Outcome, d.Reason = "denied", "conflict"
	case errors.Is(cause, ErrDenied), errors.Is(cause, pgx.ErrNoRows), pg != nil && pg.ConstraintName == "retain_full_admin":
		cause = ErrDenied
		d.Outcome, d.Reason = "denied", "policy_denied"
	default:
		cause = fmt.Errorf("employee change: %s", database.FailureKind(cause))
		d.Outcome, d.Reason = "failed", "database_error"
	}
	if err := database.WithApproval(audit, db, database.Decision{Scope: "audit"}, func(tx pgx.Tx) error { return lifecycledb.New(tx).RecordDecision(audit, d) }); err != nil {
		return fmt.Errorf("record employee failure: %s", database.FailureKind(err))
	}
	return cause
}
