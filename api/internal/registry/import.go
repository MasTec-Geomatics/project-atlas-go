package registry

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
)

// ImportSources plans a create-only web import. Both preview and apply read the
// catalog under the same lock as CreateCompatible. A preview never allocates IDs.
func (s Store) ImportSources(ctx context.Context, actor string, sources []LegacySource, apply bool) ([]string, error) {
	if strings.TrimSpace(actor) == "" || len(sources) == 0 {
		return nil, ErrSourceConfiguration
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := registrydb.New(tx)
	if err := q.LockDatasetNames(ctx); err != nil {
		return nil, err
	}
	index, err := sourceIndex(ctx, q)
	if err != nil {
		return nil, err
	}

	status := make([]string, len(sources))
	names := make(map[string][]string)
	type candidate struct {
		entry      legacyEntry
		providerID int64
	}
	var pending []candidate
	for i, source := range sources {
		entry, err := source.prepare()
		if err != nil {
			status[i] = "invalid"
			apply = false
			continue
		}
		providers, err := q.ProvidersForHost(ctx, entry.host)
		if err != nil {
			return nil, err
		}
		if len(providers) != 1 {
			status[i] = "invalid"
			apply = false
			continue
		}
		if _, ok := names[entry.schema]; !ok {
			names[entry.schema], err = q.DatasetNames(ctx, entry.schema)
			if err != nil {
				return nil, err
			}
		}
		if conflictsWithView(names[entry.schema], entry.table) {
			status[i] = "conflict"
			apply = false
			continue
		}
		state := ""
		if source.State != nil {
			state = *source.State
		}
		status[i] = index.add(source.Layer, state, entry.config, source.Enabled)
		switch status[i] {
		case "conflict":
			apply = false
		case "new":
			names[entry.schema] = append(names[entry.schema], entry.table)
			pending = append(pending, candidate{entry, providers[0]})
		}
	}
	if !apply {
		return status, nil
	}
	for _, item := range pending {
		if _, err := createCompatible(ctx, q, actor, item.entry, item.providerID); err != nil {
			return nil, err
		}
	}
	return status, tx.Commit(ctx)
}

type sourceKey struct {
	layer, state, url, sourceLayer, file string
}

type sourceSettings struct {
	config  Config
	enabled bool
}

type importIndex map[sourceKey][]sourceSettings

func sourceIndex(ctx context.Context, q *registrydb.Queries) (importIndex, error) {
	rows, err := q.CatalogSources(ctx)
	if err != nil {
		return nil, err
	}
	index := make(importIndex)
	for _, row := range rows {
		var config Config
		if err := json.Unmarshal(row.Configuration, &config); err != nil {
			return nil, err
		}
		index.add(row.PublicationSchema+"."+row.PublicationTable, row.State.String, config, row.Enabled)
	}
	return index, nil
}

func (index importIndex) add(layer, state string, config Config, enabled bool) string {
	key := sourceKey{layer, state, config.Endpoint, config.Layer, config.ArchiveMember}
	// Web exports reflect effective clipping even if the stored flag differs.
	if state == "" {
		config.ClipToState = FederalClip(layer)
	}
	if len(config.Keep) == 0 {
		config.Keep = nil
	}
	settings := sourceSettings{config, enabled}
	for _, existing := range index[key] {
		if reflect.DeepEqual(existing, settings) {
			return "unchanged"
		}
	}
	conflict := len(index[key]) > 0
	index[key] = append(index[key], settings)
	if conflict {
		return "conflict"
	}
	return "new"
}
