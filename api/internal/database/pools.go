package database

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Pools struct {
	Atlas     *pgxpool.Pool
	IAM       *pgxpool.Pool
	Reference *pgxpool.Pool
}

func Open(ctx context.Context, atlasURL, referenceURL, iamUser, iamPassword string) (Pools, error) {
	atlas, err := openPool(ctx, atlasURL, "atlas")
	if err != nil {
		return Pools{}, err
	}
	reference, err := openPool(ctx, referenceURL, "reference")
	if err != nil {
		atlas.Close()
		return Pools{}, err
	}
	iam, err := openIAM(ctx, atlas, reference, iamUser, iamPassword)
	if err != nil {
		reference.Close()
		atlas.Close()
		return Pools{}, err
	}
	return Pools{Atlas: atlas, IAM: iam, Reference: reference}, nil
}

// Use the same Atlas endpoint and TLS settings without inheriting a runtime login.
func openIAM(ctx context.Context, atlas, reference *pgxpool.Pool, user, password string) (*pgxpool.Pool, error) {
	authority := os.Getenv("ATLAS_IAM_AUTHORITY_PASSWORD")
	if user != "atlas_iam" || password == "" || authority == "" || authority == password {
		return nil, errors.New("atlas_iam and distinct IAM administration and authority passwords required")
	}
	config := atlas.Config()
	for _, login := range []*pgxpool.Config{config, reference.Config()} {
		if user == login.ConnConfig.User || password == login.ConnConfig.Password || authority == login.ConnConfig.Password || login.ConnConfig.User == "atlas_iam_authority" {
			return nil, errors.New("IAM requires separate database credentials")
		}
	}
	config.ConnConfig.User, config.ConnConfig.Password = user, password
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("initialize IAM database pool")
	}
	return pool, nil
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
	if err := p.IAM.Ping(ctx); err != nil {
		return errors.New("IAM database unavailable")
	}
	if err := p.Reference.Ping(ctx); err != nil {
		return errors.New("reference database unavailable")
	}
	return nil
}

func (p Pools) Close() {
	p.Reference.Close()
	p.IAM.Close()
	p.Atlas.Close()
}
