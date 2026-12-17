package lifecycle

import (
	"context"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle/lifecycledb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision"
	"github.com/jackc/pgx/v5/pgtype"
)

func (op *operation) start(ctx context.Context, q *lifecycledb.Queries, user lifecycledb.EmployeeRow, provider Provider) (string, error) {
	if !canEnroll(op.Action, user.Status) {
		return "", ErrDenied
	}
	independent := user.Privileged || op.Action == "recover" || (op.Action == "link" && user.Status == "active" && user.Unlinked)
	state := "pending"
	issuer, subject := op.Issuer, op.Subject
	if op.LinkID != 0 {
		old, err := q.ActiveLink(ctx, lifecycledb.ActiveLinkParams{ID: op.LinkID, UserID: op.UserID})
		if err != nil {
			return "", err
		}
		if op.Action == "unlink" {
			if !independent {
				return "revoked", retire(ctx, q, op.UserID, op.LinkID)
			}
			issuer, subject, state = old.Issuer, old.Subject, "awaiting_approval"
		}
	}
	if op.Action == "invite" {
		_, canBind := provider.(InvitationVerifier)
		if provider == nil || (subject == "" && !canBind) {
			state = Unsupported
		}
	}
	if op.Action != "unlink" && subject != "" {
		if err := available(ctx, q, issuer, subject); err != nil {
			return "", err
		}
	}
	if err := q.ReleaseExpired(ctx, lifecycledb.ReleaseExpiredParams{UserID: op.UserID, Issuer: issuer, Subject: subject}); err != nil {
		return "", err
	}
	id, err := q.OpenEnrollment(ctx, lifecycledb.OpenEnrollmentParams{
		UserID: op.UserID, Action: op.Action, Issuer: issuer, Subject: subject, Link: op.LinkID,
		Requester: op.actor.EmployeeID, Independent: independent, State: state,
	})
	op.EnrollmentID = id
	return state, err
}

func canEnroll(action, status string) bool {
	if action == "invite" {
		return status == "pending"
	}
	return status == "active" || (action == "link" && status == "pending")
}

func available(ctx context.Context, q *lifecycledb.Queries, issuer, subject string) error {
	exists, err := q.PairExists(ctx, lifecycledb.PairExistsParams{Issuer: issuer, Subject: subject})
	if err != nil {
		return err
	}
	if exists {
		return ErrDenied
	}
	return nil
}

func retire(ctx context.Context, q *lifecycledb.Queries, user, link int64) error {
	return requireOne(q.RetireLink(ctx, lifecycledb.RetireLinkParams{ID: link, UserID: user}))
}

func requireOne(count int64, err error) error {
	if err == nil && count != 1 {
		return ErrDenied
	}
	return err
}

func (op *operation) prove(ctx context.Context, q *lifecycledb.Queries, user lifecycledb.EmployeeRow, e lifecycledb.CurrentEnrollmentRow) (string, error) {
	if !canEnroll(e.Action, user.Status) || e.Action == "unlink" || e.Issuer != op.actor.Issuer {
		return "", ErrDenied
	}
	if e.Action == "invite" {
		if e.State != Sent {
			return "", ErrDenied
		}
	} else if e.State != "pending" {
		return "", ErrDenied
	}
	if e.Subject == "" {
		if !op.verified {
			return "", ErrDenied
		}
		// This subject became known only after delivery. Release a prior
		// expired reservation under the same lock before binding the pair.
		if err := q.ReleaseExpired(ctx, lifecycledb.ReleaseExpiredParams{UserID: op.UserID, Issuer: e.Issuer, Subject: op.actor.Subject}); err != nil {
			return "", err
		}
	} else if e.Subject != op.actor.Subject {
		return "", ErrDenied
	}
	if !identity.SessionCurrent(op.actor.AuthenticatedAt, user.AuthenticationCutoff) || !provision.Fresh(op.actor, time.Now()) {
		return "", identity.ErrUnauthenticated
	}
	if err := available(ctx, q, e.Issuer, op.actor.Subject); err != nil {
		return "", err
	}
	return "proved", requireOne(q.Prove(ctx, lifecycledb.ProveParams{
		Enrollment: op.EnrollmentID, Subject: op.actor.Subject,
		ProofExpires: pgtype.Timestamptz{Time: op.actor.AuthenticatedAt.Add(5 * time.Minute), Valid: true},
	}))
}

func (op *operation) confirm(ctx context.Context, q *lifecycledb.Queries, user lifecycledb.EmployeeRow, e lifecycledb.CurrentEnrollmentRow) (string, error) {
	if !canEnroll(e.Action, user.Status) || !present(e.Subject) {
		return "", ErrDenied
	}
	// A newly privileged employee needs independent approval even if the
	// request predated the grant. Losing the grant cannot relax a prior hold.
	if (e.Independent || user.Privileged) && e.RequestedBy == op.actor.EmployeeID {
		return "", ErrDenied
	}
	if err := requireOne(q.Confirm(ctx, op.EnrollmentID)); err != nil {
		return "", err
	}
	if e.Action == "unlink" {
		return "revoked", retire(ctx, q, op.UserID, e.LinkID)
	}
	if e.State != "proved" {
		return "", ErrDenied
	}
	if err := available(ctx, q, e.Issuer, e.Subject); err != nil {
		return "", err
	}
	if err := q.AddLink(ctx, lifecycledb.AddLinkParams{UserID: op.UserID, Issuer: e.Issuer, Subject: e.Subject}); err != nil {
		return "", err
	}
	if user.Status == "pending" {
		return "active", q.SetStatus(ctx, lifecycledb.SetStatusParams{ID: op.UserID, Status: "active"})
	}
	switch e.Action {
	case "recover":
		return "confirmed", retire(ctx, q, op.UserID, e.LinkID)
	case "link":
		return "confirmed", q.TouchEmployee(ctx, op.UserID)
	}
	return "", ErrDenied
}
