package pipeline

import (
	"context"
	"sync"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (p *Pipeline) ProviderPermit(providerID int64, minimumSpacing time.Duration) acquisition.Permit {
	return func(ctx context.Context) (func(time.Duration), error) {
		conn, err := p.providerPool.Acquire(ctx)
		if err != nil {
			return nil, providerError(ctx)
		}
		q := pipelinedb.New(conn)
		if err := q.LockProvider(ctx, providerID); err != nil {
			discardBudgetConnection(conn)
			return nil, providerError(ctx)
		}
		var once sync.Once
		stop := func(cooldown time.Duration) {
			once.Do(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if cooldown > 0 {
					err := q.ExtendProviderCooldown(ctx, pipelinedb.ExtendProviderCooldownParams{
						ProviderID: providerID, Milliseconds: cooldown.Milliseconds(),
					})
					if err != nil {
						p.logger.Warn("provider_cooldown_record_failed", "provider_id", providerID)
					}
				}
				unlocked, err := q.UnlockProvider(ctx, providerID)
				if err != nil || !unlocked {
					discardBudgetConnection(conn)
					return
				}
				conn.Release()
			})
		}
		delay, err := q.ProviderDelayMillis(ctx, providerID)
		if err == nil {
			err = waitForProvider(ctx, time.Duration(delay)*time.Millisecond)
		}
		if err == nil {
			err = q.ExtendProviderCooldown(ctx, pipelinedb.ExtendProviderCooldownParams{
				ProviderID: providerID, Milliseconds: minimumSpacing.Milliseconds(),
			})
		}
		if err != nil {
			stop(0)
			return nil, providerError(ctx)
		}
		return stop, nil
	}
}

func providerError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return &acquisition.Failure{Kind: acquisition.ProviderBudget, Retryable: true}
}

func waitForProvider(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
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
