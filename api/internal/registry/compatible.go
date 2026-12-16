package registry

import (
	"context"
	"errors"
	"fmt"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
)

var ErrSourceConfiguration = errors.New("invalid source configuration")

func FromCompatible(source LegacySource) (Config, error) {
	entry, err := source.prepare()
	if err != nil {
		return Config{}, fmt.Errorf("%w: %v", ErrSourceConfiguration, err)
	}
	return entry.config, nil
}

type CreatedSource struct {
	APIID    int64
	Revision Revision
}

func (s Store) CreateCompatible(ctx context.Context, actor string, source LegacySource) (CreatedSource, error) {
	entry, err := source.prepare()
	if err != nil {
		return CreatedSource{}, fmt.Errorf("%w: %v", ErrSourceConfiguration, err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CreatedSource{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := registrydb.New(tx)
	providers, err := q.ProvidersForHost(ctx, entry.host)
	if err != nil {
		return CreatedSource{}, err
	}
	if len(providers) != 1 {
		return CreatedSource{}, fmt.Errorf("%w: endpoint must match one registered provider", ErrSourceConfiguration)
	}
	if err := q.LockDatasetNames(ctx); err != nil {
		return CreatedSource{}, err
	}
	created, err := createCompatible(ctx, q, actor, entry, providers[0])
	if err != nil {
		return CreatedSource{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CreatedSource{}, err
	}
	return created, nil
}

func createCompatible(ctx context.Context, q *registrydb.Queries, actor string, entry legacyEntry, providerID int64) (CreatedSource, error) {
	datasetID, err := registerDataset(ctx, q, entry)
	if err != nil {
		return CreatedSource{}, err
	}
	id, err := q.CreateSource(ctx, registrydb.CreateSourceParams{DatasetID: datasetID, ProviderID: providerID})
	if err != nil {
		return CreatedSource{}, err
	}
	current, err := q.LockSource(ctx, id)
	if err != nil {
		return CreatedSource{}, err
	}
	revision, err := insertRevision(ctx, q, id, current.RequestPolicy, Revision{
		Actor: actor, State: entry.source.State, Enabled: entry.source.Enabled, Config: entry.config,
	})
	if err != nil {
		return CreatedSource{}, err
	}
	return CreatedSource{APIID: current.ApiSourceID, Revision: revision}, nil
}
