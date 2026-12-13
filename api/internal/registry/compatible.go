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

func (s Store) CreateCompatible(ctx context.Context, actor string, source LegacySource) (int64, error) {
	entry, err := source.prepare()
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrSourceConfiguration, err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := registrydb.New(tx)
	providers, err := q.ProvidersForHost(ctx, entry.host)
	if err != nil {
		return 0, err
	}
	if len(providers) != 1 {
		return 0, fmt.Errorf("%w: endpoint must match one registered provider", ErrSourceConfiguration)
	}
	dataset := registrydb.CreateLegacyDatasetParams{PublicationSchema: entry.schema, PublicationTable: entry.table}
	if err := q.CreateLegacyDataset(ctx, dataset); err != nil {
		return 0, err
	}
	datasetID, err := q.LegacyDatasetID(ctx, registrydb.LegacyDatasetIDParams(dataset))
	if err != nil {
		return 0, err
	}
	id, err := q.CreateSource(ctx, registrydb.CreateSourceParams{DatasetID: datasetID, ProviderID: providers[0]})
	if err != nil {
		return 0, err
	}
	current, err := q.LockSource(ctx, id)
	if err != nil {
		return 0, err
	}
	if _, err := insertRevision(ctx, q, id, current.RequestPolicy, Revision{
		Actor: actor, State: source.State, Enabled: source.Enabled, Config: entry.config,
	}); err != nil {
		return 0, err
	}
	apiID, err := q.SourceAPIID(ctx, id)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return apiID, nil
}
