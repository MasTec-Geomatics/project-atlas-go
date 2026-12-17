package dbaccess

import (
	"context"
	"errors"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess/accessdb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errUnverified = errors.New("database access unverified, reconcile immediately")

func Pending(ctx context.Context, db *pgxpool.Pool) ([]Job, error) {
	q := accessdb.New(db)
	if err := q.CloseUnmanaged(ctx); err != nil {
		return nil, identity.ErrUnavailable
	}
	rows, err := q.Due(ctx)
	if err != nil {
		return nil, identity.ErrUnavailable
	}
	jobs := make([]Job, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, Job{OperationID: row.OperationID, Urgent: row.Urgent})
	}
	return jobs, nil
}

// Redeem consumes the one-use authorization before sending the transient
// verifier. Loss of either connection cannot make the proof reusable.
func Redeem(ctx context.Context, db *pgxpool.Pool, actor identity.Subject, r Redemption, verifier string, execute dbtarget.Execute) (Status, error) {
	if verifier == "" || execute == nil {
		return Status{}, ErrInvalid
	}
	c := Change{Action: r.Action, UserID: actor.EmployeeID, Key: r.Key, Version: r.Version}
	op, err := admit(ctx, db, actor, c, r.OperationID, true)
	if err != nil {
		return Status{}, err
	}
	var result operation
	err = transaction(ctx, db, actor.EmployeeID, c.UserID, "execute", func(q *accessdb.Queries) error {
		if err := q.SharePolicy(ctx); err != nil {
			return err
		}
		if err := q.LockAccount(ctx, c.UserID); err != nil {
			return err
		}
		latest, err := q.Current(ctx, c.UserID)
		if err != nil {
			return err
		}
		if latest.OperationID != op.OperationID || latest.State != "uncertain" {
			return ErrConflict
		}
		if op.Action == "setup" {
			var id pgtype.UUID
			if id.Scan(r.OperationID) != nil {
				return ErrInvalid
			}
			valid, err := authorizedSetup(ctx, q, id)
			if err != nil {
				return err
			}
			if !valid {
				return ErrConflict
			}
		}
		link, err := authority(ctx, q, actor, true, true)
		if err != nil {
			return err
		}
		if link != op.ActorLink.Int64 {
			return ErrDenied
		}
		result, err = apply(ctx, q, op, op.Action, verifier, execute)
		return err
	})
	if err != nil {
		return Status{}, err
	}
	if result.State != "applied" {
		return Status{}, errUnverified
	}
	return status(result), nil
}

// Process trusts only the current Atlas intent. The account lock remains
// held through the target call. Policy is checked at admission to that call.
func Process(ctx context.Context, db *pgxpool.Pool, id string, execute dbtarget.Execute) error {
	var result operation
	err := transaction(ctx, db, -1, 0, "execute", func(q *accessdb.Queries) error {
		var uuid pgtype.UUID
		if uuid.Scan(id) != nil || uuid.String() != id {
			return audit(ctx, q, -1, "execute", "denied", "unknown_operation", operation{}, operation{})
		}
		employee, err := q.Lookup(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return audit(ctx, q, -1, "execute", "denied", "unknown_operation", operation{}, operation{OperationID: uuid})
		}
		if err != nil {
			return err
		}
		if err := q.SharePolicy(ctx); err != nil {
			return err
		}
		if err := q.LockAccount(ctx, employee); err != nil {
			return err
		}
		op, err := q.Current(ctx, employee)
		if err != nil {
			return err
		}
		if op.OperationID != uuid || op.State != "pending" && time.Now().Before(op.NextCheck) {
			return nil
		}
		action := op.Action
		switch {
		case op.State == "applied" || op.State == "uncertain" || op.State == "denied" || op.Action == "setup" || op.Action == "rotate":
			action = "inspect"
		case !op.Urgent:
			allowed, err := q.CanGrant(ctx, uuid)
			if err != nil {
				return err
			}
			if !allowed {
				denied, err := q.Save(ctx, accessdb.SaveParams{OperationID: uuid, Result: "denied", Observed: "unknown", Inherited: []string{}})
				if err != nil {
					return err
				}
				return audit(ctx, q, -1, "execute", "denied", "authority_lost", op, denied)
			}
		}
		result, err = apply(ctx, q, op, action, "", execute)
		return err
	})
	if err == nil && (result.State == "failed" || result.State == "uncertain" || result.Drift || result.Generation > 0 && result.Observed == "unknown") {
		return errUnverified
	}
	return err
}

func apply(ctx context.Context, q *accessdb.Queries, op operation, action, verifier string, execute dbtarget.Execute) (operation, error) {
	command := dbtarget.Request{OperationID: op.OperationID.String(), EmployeeID: op.UserID, Generation: op.Generation, Action: action, Group: op.DesiredGroup, Verifier: verifier}
	expected := op
	if op.State == "denied" {
		var err error
		expected, err = q.LastApplied(ctx, op.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			expected.Desired = "disabled"
		} else if err != nil {
			return operation{}, err
		}
	}
	// Bound the shared policy barrier, leaving time to persist the observation.
	call, cancel := context.WithTimeout(ctx, 20*time.Second)
	observed, targetErr := execute(call, command)
	cancel()
	params := accessdb.SaveParams{OperationID: op.OperationID, Observed: "unknown", Inherited: []string{}, Result: "failed", Drift: observed.Drift}
	reason, outcome, event := "unverified", "failed", "execute"
	if action == "inspect" {
		event = "inspect"
		// Inspection outages affect the evidence only. Keep the receipt so
		// the next job can never replay an applied operation.
		params.Result = op.State
	}
	if targetErr == nil {
		params.Login, params.ObservedGroup, params.Terminated = observed.Login, observed.Group, observed.Terminated
		params.Inherited = append(params.Inherited, observed.Inherited...)
		params.Observed = "disabled"
		if observed.Login == "" {
			params.Observed = "missing"
		} else if observed.Enabled {
			params.Observed = "enabled"
		}
		absent := observed.Login == "" && expected.Desired == "disabled"
		params.Drift = observed.Drift || (!absent && (observed.Login == "" || observed.Generation != expected.Generation)) ||
			observed.Group != expected.DesiredGroup || observed.Enabled != (expected.Desired == "enabled")
		if expected.Urgent && !observed.Terminated {
			params.Drift = true
		}
		if !params.Drift {
			params.Result, reason, outcome = "applied", "observed", "success"
		}
	}
	if op.State == "uncertain" && (action == "inspect" || params.Result != "applied") {
		params.Result, outcome = "uncertain", "uncertain"
	}
	if op.State == "denied" {
		params.Result = "denied"
	}
	saved, err := q.Save(ctx, params)
	if err != nil {
		return operation{}, err
	}
	if err := audit(ctx, q, -1, event, outcome, reason, op, saved); err != nil {
		return operation{}, err
	}
	if saved.Desired == "disabled" && saved.State == "applied" && saved.Terminated && !saved.Drift {
		err = q.Confirm(ctx, op.UserID)
	} else if saved.State == "uncertain" || saved.Drift && (saved.Desired != "disabled" || action == "inspect") {
		err = q.Contain(ctx, accessdb.ContainParams{Employee: op.UserID, Operation: op.OperationID})
	}
	return saved, err
}
