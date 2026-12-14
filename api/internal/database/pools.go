package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Pools struct {
	Atlas     *pgxpool.Pool
	Reference *pgxpool.Pool
}

func Open(ctx context.Context, atlasURL, referenceURL string) (Pools, error) {
	atlas, err := openPool(ctx, atlasURL, "atlas")
	if err != nil {
		return Pools{}, err
	}
	reference, err := openPool(ctx, referenceURL, "reference")
	if err != nil {
		atlas.Close()
		return Pools{}, err
	}
	return Pools{Atlas: atlas, Reference: reference}, nil
}

func openPool(ctx context.Context, dsn, name string) (*pgxpool.Pool, error) {
	if dsn == "" {
		return nil, fmt.Errorf("%s database URL is required", name)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid %s database URL or pool configuration", name)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("initialize %s database pool", name)
	}
	return pool, nil
}

func (p Pools) Ready(ctx context.Context) error {
	if err := p.Atlas.Ping(ctx); err != nil {
		return errors.New("atlas database unavailable")
	}
	if err := p.Reference.Ping(ctx); err != nil {
		return errors.New("reference database unavailable")
	}
	return nil
}

func (p Pools) Close() {
	p.Reference.Close()
	p.Atlas.Close()
}
