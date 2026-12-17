package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle/lifecycledb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	Sent        = "sent"
	Unsupported = "unsupported"
	Ambiguous   = "ambiguous"
)

// Invitation carries an opaque operation reference and an intended account.
// Provider secrets, payloads and invitation URLs stay behind the adapter.
type Invitation struct {
	ID, Issuer, Subject, Email string
	ExpiresAt                  time.Time
}

type Provider interface {
	Invite(context.Context, Invitation) (string, error)
	Lookup(context.Context, Invitation) (string, error)
	Revoke(ctx context.Context, issuer, subject string) error
}

// InvitationVerifier binds a provider-created account to an invitation using
// server-only evidence when its exact subject is unknown at delivery time.
type InvitationVerifier interface {
	VerifyInvitation(ctx context.Context, enrollmentID, issuer, subject string) (bool, error)
}

func (op *operation) verifyInvitation(ctx context.Context, q *lifecycledb.Queries, p Provider) error {
	e, err := q.CurrentEnrollment(ctx, op.EnrollmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} // An expired receipt may still replay.
	if err != nil {
		return err
	}
	if e.Action != "invite" || e.State != Sent || e.Subject != "" || e.Issuer != op.actor.Issuer {
		return nil
	}
	v, ok := p.(InvitationVerifier)
	if !ok {
		return identity.ErrUnavailable
	}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	op.verified, err = v.VerifyInvitation(bounded, op.EnrollmentID, op.actor.Issuer, op.actor.Subject)
	if err != nil {
		return identity.ErrUnavailable
	}
	return nil
}

func (op *operation) deliver(ctx context.Context, db *pgxpool.Pool, p Provider, r Result) (Result, error) {
	q := lifecycledb.New(db)
	row, err := q.Invitation(ctx, r.EnrollmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return op.currentReceipt(ctx, q)
	}
	if err != nil {
		return Result{}, fmt.Errorf("read invitation: %s", database.FailureKind(err))
	}
	invite := Invitation{ID: r.EnrollmentID, Issuer: row.Issuer, Subject: row.Subject, Email: row.Email, ExpiresAt: row.ExpiresAt.Time}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Only the creator may submit. Ambiguous outcomes always go through
	// provider lookup, including an interruption before the first response.
	state := Ambiguous
	if p != nil {
		if op.replay {
			state, err = p.Lookup(bounded, invite)
		} else {
			state, err = p.Invite(bounded, invite)
		}
		if err != nil || (state != Sent && (state != Unsupported || op.replay)) {
			state = Ambiguous
		}
	}
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if err := database.WithApproval(cleanup, db, database.Decision{Scope: "provider", Operation: r.OperationID}, func(tx pgx.Tx) error {
		return lifecycledb.New(tx).InvitationResult(cleanup, lifecycledb.InvitationResultParams{Enrollment: r.EnrollmentID, Operation: r.OperationID, State: state})
	}); err != nil {
		return Result{}, fmt.Errorf("record invitation result: %s", database.FailureKind(err))
	}
	return op.currentReceipt(cleanup, q)
}

func (op *operation) currentReceipt(ctx context.Context, q *lifecycledb.Queries) (Result, error) {
	row, err := q.Receipt(ctx, op.key)
	if err != nil {
		return Result{}, fmt.Errorf("read employee receipt: %s", database.FailureKind(err))
	}
	return fromReceipt(row), nil
}

func (op *operation) revoke(ctx context.Context, db *pgxpool.Pool, p Provider, r Result) error {
	// A second transaction holds only this employee's lock across the bounded
	// provider call. Leave the durable intent pending if reactivation won.
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer stop()
	err := database.WithApproval(cleanup, db, database.Decision{Scope: "provider", Operation: r.OperationID}, func(tx pgx.Tx) error {
		q := lifecycledb.New(tx)
		current, err := lockRevocation(bounded, q, r.UserID, r.OperationID)
		if err != nil || !current {
			return err
		}
		state := "confirmed"
		for _, account := range op.accounts {
			if p == nil || p.Revoke(bounded, account.Issuer, account.Subject) != nil {
				state = "pending"
			}
		}
		return q.RevocationResult(cleanup, lifecycledb.RevocationResultParams{Operation: r.OperationID, Employee: r.UserID, State: state})
	})
	if err != nil {
		return fmt.Errorf("record revocation result: %s", database.FailureKind(err))
	}
	return nil
}

func lockRevocation(ctx context.Context, q *lifecycledb.Queries, employee int64, operationID string) (bool, error) {
	acquired, err := q.TryRevocationLock(ctx, employee)
	if err != nil || !acquired {
		return false, err
	}
	// Contact edits advance the employee version without ending deactivation.
	return q.CurrentRevocation(ctx, lifecycledb.CurrentRevocationParams{Employee: employee, Operation: operationID})
}
