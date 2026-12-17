package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle/lifecycledb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type invitationRevoker interface {
	RevokeInvitation(context.Context, Invitation) error
}

// Reconcile handles a bounded batch, prioritizing session revocation. Each
// retry holds its own claim until the provider result and audit commit.
func Reconcile(ctx context.Context, db *pgxpool.Pool, provider Provider) error {
	for range 4 {
		more, err := retryProvider(ctx, db, provider)
		if err != nil {
			return fmt.Errorf("reconcile provider: %s", database.FailureKind(err))
		}
		if !more {
			break
		}
	}
	return nil
}

func retryProvider(ctx context.Context, db *pgxpool.Pool, provider Provider) (bool, error) {
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer stop()
	var more bool
	err := pgx.BeginTxFunc(cleanup, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := lifecycledb.New(tx)
		r, err := q.NextProviderRetry(bounded)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Obtain permission to persist the result before contacting the provider.
		if err := database.Approve(bounded, tx, database.Decision{Scope: "provider", Operation: r.OperationID}); err != nil {
			return err
		}
		var confirmed bool
		if r.EnrollmentID != "" {
			p, ok := provider.(invitationRevoker)
			confirmed = ok && p.RevokeInvitation(bounded, Invitation{ID: r.EnrollmentID, Issuer: r.Issuer, Email: r.Recipient}) == nil
		} else {
			// Recheck in a fresh snapshot after taking the same barrier used
			// by the immediate API path and by direct reactivation.
			current, err := lockRevocation(bounded, q, r.UserID, r.OperationID)
			if err != nil || !current {
				return err
			}
			accounts, err := q.RevocationAccounts(bounded, lifecycledb.RevocationAccountsParams{UserID: r.UserID, Links: r.LinkIds})
			if err != nil {
				return err
			}
			confirmed = len(accounts) == len(r.LinkIds)
			for _, account := range accounts {
				if provider == nil || provider.Revoke(bounded, account.Issuer, account.Subject) != nil {
					confirmed = false
				}
			}
		}
		// A shutdown must not spend a retry. A provider-only timeout
		// still counts, and confirmed results survive cancellation.
		if !confirmed && ctx.Err() != nil {
			return ctx.Err()
		}
		more = ctx.Err() == nil
		return q.FinishProviderRetry(cleanup, lifecycledb.FinishProviderRetryParams{
			UserID: r.UserID, Operation: r.OperationID, Confirmed: confirmed,
		})
	})
	return more, err
}
