package dbaccess

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"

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
	err = transaction(ctx, db, actor.EmployeeID, c.UserID, "execute", func(tx pgx.Tx, q *accessdb.Queries) error {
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
			valid, err := authorizedSetup(ctx, q, op)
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
		if err := database.Approve(ctx, tx, database.Decision{Scope: "execute", Operation: op.OperationID.String(), Employee: op.UserID}); err != nil {
			return err
		}
		result, err = apply(ctx, q, op, op.Action, verifier, execute)
		return err
	})
	if err != nil {
		return Status{}, err
	}
	if setupRefused(result) {
		return Status{}, ErrConflict
	}
	if result.State != "applied" {
		return Status{}, errUnverified
	}
	return status(result), nil
}

// Process trusts only the current Atlas intent. The account lock remains
// held through the target call. Policy is checked at admission to that call.
func Process(ctx context.Context, db *pgxpool.Pool, id string, execute dbtarget.Execute) error {
	// Persist dispatch intent separately. Losing the result transaction must
	// never make a possible target commit look like an unattempted grant.
	for {
		var marked bool
		var result operation
		err := transaction(ctx, db, -1, 0, "execute", func(tx pgx.Tx, q *accessdb.Queries) error {
			unknown := func(op operation) error {
				if err := database.Approve(ctx, tx, database.Decision{Scope: "audit"}); err != nil {
					return err
				}
				return audit(ctx, q, -1, "execute", "denied", "unknown_operation", operation{}, op)
			}
			var uuid pgtype.UUID
			if uuid.Scan(id) != nil || uuid.String() != id {
				return unknown(operation{})
			}
			employee, err := q.Lookup(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return unknown(operation{OperationID: uuid})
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
			if err := database.Approve(ctx, tx, database.Decision{Scope: "execute", Operation: op.OperationID.String(), Employee: op.UserID}); err != nil {
				return err
			}
			switch {
			case op.State == "applied" || op.State == "uncertain" || op.State == "denied" || op.Action == "setup" || op.Action == "rotate":
				result, err = apply(ctx, q, op, "inspect", "", execute)
			case !op.Urgent:
				allowed, e := q.CanGrant(ctx, uuid)
				if e != nil {
					return e
				}
				if op.Recovery == "" {
					if allowed {
						marked = true
						return q.MarkGrant(ctx, uuid)
					}
					return deny(ctx, q, op)
				}
				result, err = dispatch(ctx, q, op, allowed && op.Recovery != "inspect_revoked", execute)
			case op.Desired == "disabled":
				result, err = dispatch(ctx, q, op, true, execute)
			default:
				result, err = apply(ctx, q, op, op.Action, "", execute)
			}
			return err
		})
		if marked && err == nil {
			continue
		}
		if err == nil && (result.State == "failed" && !setupRefused(result) || result.State == "uncertain" || result.Drift || result.Generation > 0 && result.Observed == "unknown") {
			return errUnverified
		}
		return err
	}
}

func deny(ctx context.Context, q *accessdb.Queries, op operation) error {
	denied, err := q.Save(ctx, accessdb.SaveParams{OperationID: op.OperationID, Result: "denied", Observed: "unknown", Inherited: []string{}})
	if err != nil {
		return err
	}
	return audit(ctx, q, -1, "execute", "denied", "authority_lost", op, denied)
}

func deferInspection(ctx context.Context, q *accessdb.Queries, op operation, recovery string) (operation, error) {
	saved, err := q.Save(ctx, accessdb.SaveParams{OperationID: op.OperationID, Result: "failed", Observed: "unknown", Inherited: []string{}, Recovery: recovery, Drift: op.Drift})
	if err != nil {
		return operation{}, err
	}
	return saved, audit(ctx, q, -1, "inspect", "uncertain", status(saved).Recovery, op, saved)
}

func matches(o dbtarget.Observation, op operation) bool {
	return o.OperationID == op.OperationID.String() && o.Generation == op.Generation && o.Stage == "applied"
}

func dispatch(ctx context.Context, q *accessdb.Queries, op operation, allowed bool, execute dbtarget.Execute) (operation, error) {
	o, err := callTarget(ctx, op, "inspect", "", execute)
	if err == nil && !allowed && o.Drift && o.Login == "" {
		// Preserve the irrevocable no-replay marker independently of operator escalation.
		op.Drift = true
		return deferInspection(ctx, q, op, "inspect_revoked")
	}
	if err != nil {
		reason := "inspect_grant"
		switch {
		case !allowed:
			reason = "inspect_revoked"
		case op.Desired == "disabled":
			reason = "verify_suspension"
		case op.Action == "reenable":
			reason = "verify_reenable"
		}
		return deferInspection(ctx, q, op, reason)
	}
	if !allowed {
		if err := deny(ctx, q, op); err != nil {
			return operation{}, err
		}
		op.State = "denied"
		return record(ctx, q, op, "inspect", o, nil)
	}
	if o.Drift && o.Login == "" || o.Generation > 0 && (o.OperationID == "" || o.Stage != "applied" && o.Stage != "drain") {
		return deferInspection(ctx, q, op, "review_binding")
	}
	if matches(o, op) {
		return record(ctx, q, op, "inspect", o, nil)
	}
	if op.Desired == "disabled" {
		if o.Generation >= op.Generation && o.OperationID != op.OperationID.String() {
			if o.Generation == math.MaxInt64 {
				return deferInspection(ctx, q, op, "generation_exhausted")
			}
			return operation{}, q.ReconcileSuspension(ctx, accessdb.ReconcileSuspensionParams{Intent: op.OperationID, Retained: o.Generation})
		}
	} else if op.Action == "reenable" {
		prior, err := q.LastApplied(ctx, op.UserID)
		if err != nil {
			return operation{}, err
		}
		if !matches(o, prior) || prior.Desired != "disabled" || !prior.TerminationReceipt || o.Drift || o.Enabled || o.Group != "" || !o.Terminated {
			return deferInspection(ctx, q, op, "verify_reenable")
		}
	} else if o.Generation >= op.Generation || o.Drift {
		return deferInspection(ctx, q, op, "review_binding")
	}
	return apply(ctx, q, op, op.Action, "", execute)
}

func callTarget(ctx context.Context, op operation, action, verifier string, execute dbtarget.Execute) (dbtarget.Observation, error) {
	call, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return execute(call, dbtarget.Request{OperationID: op.OperationID.String(), EmployeeID: op.UserID, Generation: op.Generation, Action: action, Group: op.DesiredGroup, Verifier: verifier})
}

func apply(ctx context.Context, q *accessdb.Queries, op operation, action, verifier string, execute dbtarget.Execute) (operation, error) {
	o, err := callTarget(ctx, op, action, verifier, execute)
	return record(ctx, q, op, action, o, err)
}

func record(ctx context.Context, q *accessdb.Queries, op operation, action string, observed dbtarget.Observation, targetErr error) (operation, error) {
	expected := op
	if op.State == "denied" || setupRefused(op) {
		var err error
		expected, err = q.LastApplied(ctx, op.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			expected.Desired = "disabled"
		} else if err != nil {
			return operation{}, err
		}
	}
	// A startup without a published identity does not establish drift.
	// Keep the existing receipt and retry instead of issuing another disable.
	if targetErr == nil && expected.Urgent && observed.Unresolved && !observed.Drift &&
		matches(observed, expected) && !observed.Enabled && observed.Group == expected.DesiredGroup {
		targetErr = errUnverified
	}
	params := accessdb.SaveParams{OperationID: op.OperationID, Observed: "unknown", Inherited: []string{}, Result: "failed", Drift: observed.Drift}
	if targetErr != nil {
		params.Drift = params.Drift || op.Drift
		params.Recovery = op.Recovery
	}
	reason, outcome, event := "unverified", "failed", "execute"
	if action == "inspect" {
		event = "inspect"
		// Inspection outages affect the evidence only. Keep the receipt so
		// the next job can never replay an applied operation.
		if op.State != "pending" {
			params.Result = op.State
		}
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
		if (expected.Generation > 0 || observed.Generation > 0) && !matches(observed, expected) {
			params.Drift = true
		}
		if expected.Urgent && !observed.Terminated {
			params.Drift = true
		}
		if !params.Drift {
			params.Result, reason, outcome = "applied", "observed", "success"
		}
	}
	switch {
	case action == "setup" && errors.Is(targetErr, dbtarget.ErrSetupBlocked):
		params.Result, reason = "failed", "rejected"
	case op.State == "uncertain" && (action == "inspect" || params.Result != "applied"):
		params.Result, outcome = "uncertain", "uncertain"
	case op.State == "denied" || setupRefused(op):
		params.Result = op.State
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
