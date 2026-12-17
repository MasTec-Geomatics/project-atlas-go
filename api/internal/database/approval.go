package database

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database/approvaldb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Decision contains no token, credential, verifier or provider payload.
type Decision struct {
	Scope, Action, Group, Operation   string
	Actor, Employee, Link, Generation int64
}

// Approve uses a second authenticated session with no application data grants.
// A ticket belongs to one live READ COMMITTED transaction. An intercepted
// nonce, an old ticket or either SQL password alone cannot authorize a write.
func Approve(ctx context.Context, tx pgx.Tx, d Decision) error {
	cfg := tx.Conn().Config().Copy()
	var secret string
	switch cfg.User {
	case "atlas_iam":
		secret = os.Getenv("ATLAS_IAM_AUTHORITY_PASSWORD")
	case "atlas_iam_worker":
		secret = os.Getenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD")
	default:
		// Administrative maintenance uses separate owner ACLs. Runtime pools
		// are pinned to the two guarded logins at startup.
		return nil
	}
	if secret == "" || secret == cfg.Password {
		return errors.New("independent IAM authority required")
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	nonce := rand.Text()
	binding, err := approvaldb.New(tx).BindTransaction(bounded, nonce)
	if err != nil {
		return err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	cfg.User += "_authority"
	cfg.Password = secret
	conn, err := pgx.ConnectConfig(bounded, cfg)
	if err != nil {
		return errors.New("IAM authority unavailable")
	}
	defer func() { _ = conn.Close(bounded) }()
	digest := sha256.Sum256([]byte(nonce))
	return approvaldb.New(conn).Approve(bounded, approvaldb.ApproveParams{Backend: binding.Backend, Xid: binding.Xid, Digest: digest[:], Decision: data})
}

func WithApproval(ctx context.Context, db *pgxpool.Pool, d Decision, run func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := Approve(ctx, tx, d); err != nil {
			return err
		}
		return run(tx)
	})
}
