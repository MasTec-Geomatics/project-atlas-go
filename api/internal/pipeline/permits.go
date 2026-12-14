package pipeline

import (
	"context"
	"sync"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (p *Pipeline) ProviderPermit(providerID int64, minimumSpacing time.Duration) acquisition.Permit {
	return func(ctx context.Context) (func(time.Duration) error, error) {
		for {
			conn, err := p.providerPool.Acquire(ctx)
			if err != nil {
				return nil, providerError(ctx)
			}
			q := pipelinedb.New(conn)
			locked, err := q.TryLockProvider(ctx, providerID)
			if err != nil {
				discardBudgetConnection(conn)
				return nil, providerError(ctx)
			}
			delay := 50 * time.Millisecond
			if !locked {
				conn.Release()
			} else {
				release := p.releaseProvider(conn, providerID)
				millis, err := q.ProviderDelayMillis(ctx, providerID)
				if err == nil && millis == 0 {
					err = q.ExtendProviderCooldown(ctx, pipelinedb.ExtendProviderCooldownParams{ProviderID: providerID, Milliseconds: minimumSpacing.Milliseconds()})
					if err == nil {
						return release, nil
					}
				}
				if releaseErr := release(0); releaseErr != nil || err != nil {
					return nil, providerError(ctx)
				}
				delay = time.Duration(millis) * time.Millisecond
			}
			// Never hold a connection while waiting for another request or cooldown.
			if err := waitForProvider(ctx, delay); err != nil {
				return nil, err
			}
		}
	}
}

func (p *Pipeline) releaseProvider(conn *pgxpool.Conn, providerID int64) func(time.Duration) error {
	var once sync.Once
	var result error
	return func(cooldown time.Duration) error {
		once.Do(func() {
			q := pipelinedb.New(conn)
			if cooldown > 0 {
				if err := recordCooldown(q, providerID, cooldown); err != nil {
					p.logger.Warn("provider_cooldown_record_failed", "provider_id", providerID, "cause", database.FailureKind(err))
					result = providerError(context.Background())
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			unlocked, err := q.UnlockProvider(ctx, providerID)
			if err != nil || !unlocked {
				discardBudgetConnection(conn)
				// Closing the session releases its advisory locks. Only a lost
				// cooldown write above makes this request unsafe to reuse.
				p.logger.Warn("provider_session_discarded", "provider_id", providerID)
				return
			}
			conn.Release()
		})
		return result
	}
}

func recordCooldown(q *pipelinedb.Queries, providerID int64, cooldown time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	params := pipelinedb.ExtendProviderCooldownParams{ProviderID: providerID, Milliseconds: cooldown.Milliseconds()}
	// Keep the session lock through one bounded retry. GREATEST makes a
	// repeated write conservative if the original acknowledgement was lost.
	if err := q.ExtendProviderCooldown(ctx, params); err == nil {
		return nil
	}
	if err := waitForProvider(ctx, 100*time.Millisecond); err != nil {
		return err
	}
	return q.ExtendProviderCooldown(ctx, params)
}

func providerError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return &acquisition.Failure{Kind: acquisition.ProviderBudget, Retryable: true}
}

func waitForProvider(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func discardBudgetConnection(conn *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = conn.Hijack().Close(ctx)
}
