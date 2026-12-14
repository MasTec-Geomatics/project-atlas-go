package pipeline

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/jackc/pgx/v5"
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
				budget, err := q.ProviderDelay(ctx, providerID)
				if errors.Is(err, pgx.ErrNoRows) {
					err = nil
				}
				if err == nil && budget.RequestPending {
					// Owning this lock proves that the earlier session ended
					// without recording a response. Its Retry-After is unknown.
					budget.Millis = acquisition.MaxProviderCooldown.Milliseconds()
					err = q.FinishProviderRequest(ctx, pipelinedb.FinishProviderRequestParams{ProviderID: providerID, Milliseconds: budget.Millis})
					if err == nil {
						p.logger.Warn("provider_cooldown_recovered", "provider_id", providerID)
					}
				}
				if err == nil && budget.Millis == 0 {
					err = q.BeginProviderRequest(ctx, pipelinedb.BeginProviderRequestParams{ProviderID: providerID, Milliseconds: minimumSpacing.Milliseconds()})
					if err == nil {
						return p.releaseProvider(conn, providerID), nil
					}
				}
				p.unlockProvider(conn, providerID)
				if err != nil {
					return nil, providerError(ctx)
				}
				delay = time.Duration(budget.Millis) * time.Millisecond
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
			deadline := time.Now().Add(cooldown)
			if err := recordCooldown(q, providerID, cooldown); err != nil {
				p.logger.Warn("provider_cooldown_record_failed", "provider_id", providerID, "cause", database.FailureKind(err))
				result = providerError(context.Background())
				go p.protectCooldown(conn, providerID, deadline)
				return
			}
			p.unlockProvider(conn, providerID)
		})
		return result
	}
}

// Keep the advisory lock while a failed cooldown write is retried. Each
// retry owns one existing pool slot, bounding concurrency. Close cancels
// retries and drains the pool before the worker exits.
func (p *Pipeline) protectCooldown(conn *pgxpool.Conn, providerID int64, deadline time.Time) {
	defer p.unlockProvider(conn, providerID)
	ctx, cancel := context.WithTimeout(p.cooldownCtx, 5*time.Second)
	defer cancel()
	q := pipelinedb.New(conn)
	for delay := time.Second; !conn.Conn().IsClosed(); delay *= 2 {
		if waitForProvider(ctx, delay) != nil {
			return
		}
		write, stop := context.WithTimeout(ctx, 3*time.Second)
		err := q.FinishProviderRequest(write, pipelinedb.FinishProviderRequestParams{ProviderID: providerID, Milliseconds: max(0, time.Until(deadline).Milliseconds()+1)})
		stop()
		if err == nil {
			return
		}
	}
}

func (p *Pipeline) unlockProvider(conn *pgxpool.Conn, providerID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	unlocked, err := pipelinedb.New(conn).UnlockProvider(ctx, providerID)
	if err != nil || !unlocked {
		discardBudgetConnection(conn)
		p.logger.Warn("provider_session_discarded", "provider_id", providerID)
		return
	}
	conn.Release()
}

func recordCooldown(q *pipelinedb.Queries, providerID int64, cooldown time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	params := pipelinedb.FinishProviderRequestParams{ProviderID: providerID, Milliseconds: cooldown.Milliseconds()}
	// Keep the session lock through one bounded retry. GREATEST makes a
	// repeated write conservative if the original acknowledgement was lost.
	if err := q.FinishProviderRequest(ctx, params); err == nil {
		return nil
	}
	if err := waitForProvider(ctx, 100*time.Millisecond); err != nil {
		return err
	}
	return q.FinishProviderRequest(ctx, params)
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
