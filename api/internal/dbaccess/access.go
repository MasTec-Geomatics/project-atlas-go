// Package dbaccess records the desired state and evidence for managed
// reference logins. Only the isolated worker can record target outcomes.
package dbaccess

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
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess/accessdb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalid  = errors.New("invalid database access request")
	ErrDenied   = errors.New("database access denied")
	ErrConflict = errors.New("database access conflict")
)

type operation = accessdb.AtlasAuthDatabaseOperation

// A reference outage can prevent River itself from dispatching inspections.
// Expire evidence at the next scheduled check even if the worker is offline.
// Audit snapshots retain the actual last recorded values.
func status(o operation) Status {
	result := snapshot(o)
	if o.Drift && o.Recovery == "inspect_revoked" {
		result.Recovery = "review_binding"
	}
	if o.Generation == 0 || o.Observed == "unknown" {
		result.Verification = "unavailable"
		return result
	}
	result.Verification = "fresh"
	if !time.Now().Before(o.NextCheck) {
		result.Verification = "expired"
		result.Observed = "unknown"
		result.ObservedGroup = ""
		result.Inherited = nil
		result.Terminated = false
	}
	return result
}

func snapshot(o operation) Status {
	if o.Generation == 0 {
		return Status{UserID: o.UserID, Observed: "unknown"}
	}
	return Status{Current: o.CurrentIntent, Recovery: o.Recovery, TerminationReceipt: o.TerminationReceipt, UserID: o.UserID, Version: o.Generation, OperationID: o.OperationID.String(), Login: o.Login, Desired: o.Desired, Group: o.DesiredGroup, State: o.State, Observed: o.Observed, ObservedGroup: o.ObservedGroup, Inherited: o.Inherited, Drift: o.Drift, Terminated: o.Terminated}
}

func authority(ctx context.Context, q *accessdb.Queries, actor identity.Subject, self, credential bool) (int64, error) {
	row, err := q.Authority(ctx, accessdb.AuthorityParams{Issuer: actor.Issuer, Subject: actor.Subject, ID: actor.EmployeeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrDenied
	}
	if err != nil {
		return 0, err
	}
	now := time.Now()
	if !now.Before(actor.ExpiresAt) || !identity.SessionCurrent(actor.AuthenticatedAt, row.AuthenticationCutoff) || credential && !provision.Fresh(actor, now) {
		return 0, identity.ErrUnauthenticated
	}
	if self && !row.Employee || !self && !row.Manager {
		return 0, ErrDenied
	}
	return row.Link, nil
}

func current(ctx context.Context, q *accessdb.Queries, id int64) (operation, error) {
	op, err := q.Current(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return operation{UserID: id}, nil
	}
	return op, err
}

func Read(ctx context.Context, db *pgxpool.Pool, actor identity.Subject, id int64) (Status, error) {
	if id == 0 {
		id = actor.EmployeeID
	}
	var op operation
	err := transaction(ctx, db, actor.EmployeeID, id, "read", func(_ pgx.Tx, q *accessdb.Queries) error {
		if err := q.LockPolicy(ctx); err != nil {
			return err
		}
		if _, err := authority(ctx, q, actor, id == actor.EmployeeID, false); err != nil {
			return err
		}
		var err error
		op, err = current(ctx, q, id)
		return err
	})
	if err != nil {
		return Status{}, err
	}
	return status(op), nil
}

func audit(ctx context.Context, q *accessdb.Queries, actor int64, action, outcome, reason string, prior, op operation) error {
	changes, err := json.Marshal(map[string]Status{"before": snapshot(prior), "after": snapshot(op)})
	if err != nil {
		return err
	}
	return q.Audit(ctx, accessdb.AuditParams{Worker: actor < 0, Employee: actor, Target: strconv.FormatInt(op.UserID, 10), Action: "database_" + action, Outcome: outcome, Reason: reason, Operation: op.OperationID, Changes: changes})
}

// Record failures outside the failed transaction. A lost commit response
// cannot establish failure, so preserve the original receipt for reconciliation.
func transaction(ctx context.Context, db *pgxpool.Pool, actor, id int64, action string, run func(pgx.Tx, *accessdb.Queries) error) error {
	if db == nil {
		return identity.ErrUnavailable
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err == nil {
		err = run(tx, accessdb.New(tx))
		if err == nil {
			err = tx.Commit(ctx)
			if err == nil {
				return nil
			}
			if !database.CommitRejected(err) {
				return errors.New("database access commit uncertain, reconcile by operation")
			}
		} else {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			rollback := tx.Rollback(cleanup)
			cancel()
			if rollback != nil {
				err = identity.ErrUnavailable
			}
		}
	}
	outcome, reason := "denied", "rejected"
	if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrDenied) && !errors.Is(err, ErrConflict) && !errors.Is(err, identity.ErrUnauthenticated) {
		outcome, reason = "failed", "unavailable"
		err = fmt.Errorf("database control %s: %w", database.FailureKind(err), identity.ErrUnavailable)
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if database.WithApproval(cleanup, db, database.Decision{Scope: "audit"}, func(tx pgx.Tx) error {
		return audit(cleanup, accessdb.New(tx), actor, action, outcome, reason, operation{}, operation{UserID: id})
	}) != nil {
		return identity.ErrUnavailable
	}
	return err
}

func Request(ctx context.Context, db *pgxpool.Pool, actor identity.Subject, c Change) (Status, error) {
	op, err := admit(ctx, db, actor, c, "", false)
	if err != nil {
		return Status{}, err
	}
	return status(op), nil
}

func admit(ctx context.Context, db *pgxpool.Pool, actor identity.Subject, c Change, setup string, credential bool) (operation, error) {
	var result operation
	err := transaction(ctx, db, actor.EmployeeID, c.UserID, "request", func(tx pgx.Tx, q *accessdb.Queries) error {
		if c.UserID < 1 || c.Version < 0 || len(c.Key) > 128 || strings.TrimSpace(c.Key) == "" || !utf8.ValidString(c.Key) {
			return ErrInvalid
		}
		if err := q.SharePolicy(ctx); err != nil {
			return err
		}
		if err := q.LockActor(ctx, actor.EmployeeID); err != nil {
			return err
		}
		if err := q.LockAccount(ctx, c.UserID); err != nil {
			return err
		}
		link, err := authority(ctx, q, actor, credential, credential)
		if err != nil {
			return err
		}
		if credential != (actor.EmployeeID == c.UserID) {
			return ErrDenied
		}

		key := sha256.Sum256([]byte(c.Key))
		hash := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%q/%q/%q", c.UserID, c.Version, c.Action, c.Group, setup)))
		old, err := q.Receipt(ctx, accessdb.ReceiptParams{Actor: actor.EmployeeID, KeyHash: key[:]})
		if err == nil {
			if credential || !bytes.Equal(hash[:], old.RequestHash) {
				return ErrConflict
			}
			result = old
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		prior, err := current(ctx, q, c.UserID)
		if err != nil {
			return err
		}
		if c.Version != prior.Generation {
			return ErrConflict
		}
		p := accessdb.StartParams{UserID: c.UserID, Generation: c.Version + 1, Actor: actor.EmployeeID, Link: link, KeyHash: key[:], RequestHash: hash[:], Action: c.Action, DesiredGroup: c.Group}
		if err := plan(ctx, q, prior, setup, credential, &p); err != nil {
			return err
		}
		scope := "manager"
		if credential {
			scope = "credential"
		}
		if err := database.Approve(ctx, tx, database.Decision{Scope: scope, Actor: actor.EmployeeID, Employee: c.UserID, Link: link, Action: p.Action, Group: p.DesiredGroup, Generation: p.Generation}); err != nil {
			return err
		}
		if err := q.Supersede(ctx, c.UserID); err != nil {
			return err
		}
		result, err = q.Start(ctx, p)
		if err == nil && credential {
			result, err = q.Consume(ctx, result.OperationID)
		}
		if err != nil {
			return err
		}
		return audit(ctx, q, actor.EmployeeID, c.Action, result.State, "accepted", prior, result)
	})
	return result, err
}

func plan(ctx context.Context, q *accessdb.Queries, o operation, setup string, credential bool, p *accessdb.StartParams) error {
	if credential {
		if o.Drift || o.DesiredGroup == "" {
			return ErrConflict
		}
		switch p.Action {
		case "setup":
			if setup != o.OperationID.String() || o.State != "applied" && !setupRefused(o) {
				return ErrConflict
			}
			valid, err := authorizedSetup(ctx, q, o)
			if err != nil {
				return err
			}
			if !valid {
				return ErrConflict
			}
		case "rotate":
			if setup != "" || o.State != "applied" || o.Desired != "enabled" || o.Observed != "enabled" {
				return ErrConflict
			}
		default:
			return ErrInvalid
		}
		p.Want, p.DesiredGroup = "enabled", o.DesiredGroup
		return nil
	}
	if p.DesiredGroup != "" && p.DesiredGroup != "reference_reader" && p.DesiredGroup != "reference_maintainer" {
		return ErrInvalid
	}
	if (p.Action == "create") != (o.Generation == 0) {
		return ErrConflict
	}
	p.Want = "setup"
	switch p.Action {
	case "disable", "remove":
		if p.DesiredGroup != "" {
			return ErrInvalid
		}
		p.Want, p.Urgent = "disabled", true
		return nil
	case "reset":
		if p.DesiredGroup != "" {
			return ErrInvalid
		}
		if o.Desired == "disabled" || o.State != "applied" || o.Drift {
			return ErrConflict
		}
		p.Urgent, p.DesiredGroup = true, o.DesiredGroup
	case "create":
	case "assign":
		if o.State != "applied" || o.Desired == "disabled" || o.Drift {
			return ErrConflict
		}
		p.Urgent = p.DesiredGroup == "" || o.DesiredGroup == "reference_maintainer" && p.DesiredGroup == "reference_reader"
		if !p.Urgent {
			p.Want = o.Desired
		}
	case "reenable":
		if o.State != "applied" || o.Desired != "disabled" || o.Drift || !o.TerminationReceipt {
			return ErrConflict
		}
	default:
		return ErrInvalid
	}
	if !p.Urgent {
		eligible, err := q.Eligible(ctx, p.UserID)
		if err != nil {
			return err
		}
		if !eligible {
			return ErrDenied
		}
	}
	return nil
}

func setupRefused(o operation) bool {
	return o.Action == "setup" && o.State == "failed"
}

// Refused submissions consume their ID and key. A new submission is
// authorized only within the original manager's unchanged approval window.
func authorizedSetup(ctx context.Context, q *accessdb.Queries, o operation) (bool, error) {
	approval, err := q.LastApplied(ctx, o.UserID)
	if err != nil {
		return false, err
	}
	if approval.Desired != "setup" || approval.Drift || approval.DesiredGroup != o.DesiredGroup || approval.Observed != "disabled" {
		return false, nil
	}
	allowed, err := q.CanGrant(ctx, approval.OperationID)
	if err != nil || !allowed {
		return false, err
	}
	return q.CanRedeem(ctx, approval.OperationID)
}
