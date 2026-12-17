package dbtarget

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget/dbtargetdb"
)

// ErrSetupBlocked means Reference confirmed a refusal before credential DDL.
var ErrSetupBlocked = errors.New("database setup blocked by unpublished session")

// Apply runs on the isolated executor pool. Autocommit is deliberate: NOLOGIN
// must be visible to new connections before the separate signal step begins.
func Apply(ctx context.Context, db *pgxpool.Pool, req Request) (Observation, error) {
	var result Observation
	conn, err := db.Acquire(ctx)
	if err != nil {
		return result, failure(err)
	}
	defer conn.Release()
	q := dbtargetdb.New(conn)
	if req.Action != "inspect" {
		if req.Action == "setup" || req.Action == "rotate" || req.Verifier != "" {
			// Check the actual session before binding a verifier, including on pool reuse.
			cfg := conn.Conn().Config()
			secure, err := q.SecureSession(ctx)
			if err != nil || !secure || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 || cfg.Tracer != nil || cfg.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol {
				return result, errors.New("unsafe database credential path")
			}
		}
		state, err := q.ApplyChange(ctx, dbtargetdb.ApplyChangeParams{Employee: req.EmployeeID, Operation: req.OperationID, Generation: req.Generation, Action: req.Action, TargetGroup: req.Group, Verifier: req.Verifier})
		if err != nil {
			return result, failure(err)
		}
		switch state {
		case "drain":
			// A false result still commits the frozen startup set. A statement
			// cancellation rolls back that sample, so the next call must rescan.
			ok, err := q.Drain(ctx, dbtargetdb.DrainParams{Employee: req.EmployeeID, Operation: req.OperationID})
			if err != nil {
				return result, failure(err)
			}
			if !ok {
				return result, errors.New("session termination unverified")
			}
		case "setup_blocked":
			return result, ErrSetupBlocked
		case "applied":
		default:
			result.Drift = state == "drift"
			return result, errors.New("database change refused")
		}
	}
	data, err := q.Inspect(ctx, req.EmployeeID)
	if err != nil {
		return result, failure(err)
	}
	// Decode directly into Observation. In particular, Unresolved distinguishes
	// an unpublished startup from a known live session when Terminated is false.
	if json.Unmarshal(data, &result) != nil {
		return Observation{}, errors.New("invalid database observation")
	}
	if req.Action != "inspect" && result.Generation != req.Generation {
		return result, errors.New("database generation changed")
	}
	return result, nil
}

// PostgreSQL errors can include SQL text, bind values or internal query details.
func failure(err error) error {
	return fmt.Errorf("database access target: %s", database.FailureKind(err))
}
