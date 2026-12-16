package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type LegacySource struct {
	ID          int64               `json:"id"`
	Layer       string              `json:"layer"`
	State       *string             `json:"state"`
	URL         string              `json:"download_url"`
	AccessType  string              `json:"access_type"`
	Format      string              `json:"format"`
	SourceLayer string              `json:"source_layer"`
	FileName    string              `json:"file_name"`
	Keep        map[string][]string `json:"keep"`
	ClipToState bool                `json:"clip_to_state"`
	License     string              `json:"license"`
	Attribution string              `json:"attribution"`
	Enabled     bool                `json:"is_enabled"`
	Heavy       bool                `json:"is_heavy"`
}

type legacyEntry struct {
	source        LegacySource
	config        Config
	host          string
	schema, table string
}

var validLayer = regexp.MustCompile(`^(boundaries|hydro|cultural|environment|energy|utilities|land|soils|transportation|storage)\.[a-z][a-z0-9_]{0,59}$`)

// ValidLayer reserves three bytes of PostgreSQL's 63-byte identifier limit
// for the state view suffix (for example, "_tx").
func ValidLayer(layer string) bool {
	return validLayer.MatchString(layer)
}

func (source LegacySource) prepare() (legacyEntry, error) {
	return source.prepareSource(false)
}

func (source LegacySource) prepareSource(detectFormat bool) (legacyEntry, error) {
	if source.State != nil {
		if _, valid := geography.Lookup(*source.State); !valid {
			return legacyEntry{}, errors.New("invalid state code")
		}
	}
	if !ValidLayer(source.Layer) {
		return legacyEntry{}, errors.New("invalid layer name")
	}
	schema, table, _ := strings.Cut(source.Layer, ".")

	config := Config{
		Retrieval: Retrieval{Endpoint: source.URL, Format: source.Format, ArchiveMember: source.FileName, Layer: source.SourceLayer},
		Keep:      source.Keep, ClipToState: source.ClipToState, Heavy: source.Heavy,
		License: source.License, Attribution: source.Attribution,
	}
	switch source.AccessType {
	case "file":
		config.Adapter = DirectHTTP
	case "share":
		config.Adapter = GoAnywhere
	case "service":
		config.Adapter = ArcGIS
		if source.Format == "WFS" {
			config.Adapter = WFS
		}
	default:
		return legacyEntry{}, errors.New("unsupported legacy access type")
	}
	endpoint, err := url.Parse(source.URL)
	if err != nil {
		return legacyEntry{}, errors.New("invalid endpoint URL")
	}
	if config.Adapter == ArcGIS {
		query, err := ArcGISQuery(endpoint.RawQuery)
		if err != nil {
			return legacyEntry{}, errors.New("invalid ArcGIS query parameters")
		}
		count := query.Get("resultRecordCount")
		if count != "" {
			pageSize, err := strconv.Atoi(count)
			if err != nil {
				return legacyEntry{}, errors.New("invalid ArcGIS result record count")
			}
			config.PageSize = pageSize
			config.SortField = query.Get("orderByFields")
		}
	}
	if err := config.validate(detectFormat); err != nil {
		return legacyEntry{}, err
	}
	return legacyEntry{source: source, config: config, host: strings.ToLower(endpoint.Hostname()), schema: schema, table: table}, nil
}

func ValidateLegacy(sources []LegacySource) error {
	_, err := prepareLegacy(sources)
	return err
}

func prepareLegacy(sources []LegacySource) ([]legacyEntry, error) {
	if len(sources) == 0 {
		return nil, errors.New("source catalog is empty")
	}
	entries := make([]legacyEntry, 0, len(sources))
	idSeen := make(map[int64]bool, len(sources))
	var problems []error
	layers := make(map[string]bool)
	for _, source := range sources {
		// Migration 00010 reserves IDs starting at 2^40 for generated sources.
		if source.ID <= 0 || source.ID >= 1<<40 {
			problems = append(problems, fmt.Errorf("source %d: identifier outside legacy range", source.ID))
			continue
		}
		if idSeen[source.ID] {
			problems = append(problems, fmt.Errorf("source %d is duplicated", source.ID))
			continue
		}
		idSeen[source.ID] = true
		entry, err := source.prepare()
		if err != nil {
			problems = append(problems, fmt.Errorf("source %d: %w", source.ID, err))
			continue
		}
		layers[source.Layer] = true
		entries = append(entries, entry)
	}
	for layer := range layers {
		if layers[stateViewBase(layer)] {
			problems = append(problems, fmt.Errorf("%w: %s conflicts with a state view", ErrSourceConfiguration, layer))
		}
	}
	return entries, errors.Join(problems...)
}

// State views share a namespace with publication tables.
func stateViewBase(name string) string {
	i := strings.LastIndexByte(name, '_')
	if i <= 0 || len(name)-i != 3 {
		return ""
	}
	if _, ok := geography.Lookup(strings.ToUpper(name[i+1:])); !ok {
		return ""
	}
	return name[:i]
}

// Both creation paths hold LockDatasetNames until commit, so a conflicting
// table cannot be registered between the namespace check and the insert.
func registerDataset(ctx context.Context, q *registrydb.Queries, entry legacyEntry) (int64, error) {
	names, err := q.DatasetNames(ctx, entry.schema)
	if err != nil {
		return 0, err
	}
	if conflictsWithView(names, entry.table) {
		return 0, fmt.Errorf("%w: publication table conflicts with a state view", ErrSourceConfiguration)
	}
	dataset := registrydb.CreateLegacyDatasetParams{PublicationSchema: entry.schema, PublicationTable: entry.table}
	if err := q.CreateLegacyDataset(ctx, dataset); err != nil {
		return 0, err
	}
	return q.LegacyDatasetID(ctx, registrydb.LegacyDatasetIDParams(dataset))
}

type ImportError struct {
	SourceID int64
	Err      error
}

func (e *ImportError) Error() string {
	return fmt.Sprintf("import legacy source %d failed", e.SourceID)
}
func (e *ImportError) Unwrap() error { return e.Err }

type ImportResult struct {
	Inserted int `json:"inserted"`
	Existing int `json:"existing"`
}

func (s Store) ImportLegacy(ctx context.Context, actor string, sources []LegacySource) (ImportResult, error) {
	if strings.TrimSpace(actor) == "" {
		return ImportResult{}, errors.New("a migration actor is required")
	}
	entries, err := prepareLegacy(sources)
	if err != nil {
		return ImportResult{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ImportResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := registrydb.New(tx)
	if err := q.LockDatasetNames(ctx); err != nil {
		return ImportResult{}, err
	}
	var result ImportResult
	for _, entry := range entries {
		inserted, err := importEntry(ctx, q, actor, entry)
		if err != nil {
			return ImportResult{}, &ImportError{SourceID: entry.source.ID, Err: err}
		}
		if inserted {
			result.Inserted++
		} else {
			result.Existing++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

func importEntry(ctx context.Context, q *registrydb.Queries, actor string, entry legacyEntry) (bool, error) {
	legacyID := pgtype.Int8{Int64: entry.source.ID, Valid: true}
	if _, err := q.FindLegacySource(ctx, legacyID); !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	providerID, err := importProvider(ctx, q, entry.host)
	if err != nil {
		return false, err
	}
	datasetID, err := registerDataset(ctx, q, entry)
	if err != nil {
		return false, err
	}
	id, err := q.CreateLegacySource(ctx, registrydb.CreateLegacySourceParams{
		DatasetID: datasetID, ProviderID: providerID, LegacySourceID: legacyID, ApiSourceID: entry.source.ID,
	})
	if err != nil {
		return false, err
	}
	persisted, err := q.LockSource(ctx, id)
	if err != nil {
		return false, err
	}
	_, err = insertRevision(ctx, q, id, persisted.RequestPolicy, Revision{
		Actor: actor, Config: entry.config, State: entry.source.State, Enabled: entry.source.Enabled,
	})
	return err == nil, err
}

func importProvider(ctx context.Context, q *registrydb.Queries, host string) (int64, error) {
	providers, err := q.ProvidersForHost(ctx, host)
	if err != nil {
		return 0, err
	}
	if len(providers) > 1 {
		return 0, fmt.Errorf("%w: endpoint matches multiple providers", ErrSourceConfiguration)
	}
	if len(providers) == 1 {
		return providers[0], nil
	}
	sum := sha256.Sum256([]byte(host))
	slug := "legacy-host-" + hex.EncodeToString(sum[:16])
	policy, err := json.Marshal(struct {
		AllowedHosts     []string `json:"allowed_hosts"`
		WFSShorthandBBox bool     `json:"wfs_shorthand_bbox,omitempty"`
	}{AllowedHosts: []string{host}, WFSShorthandBBox: host == "sdmdataaccess.sc.egov.usda.gov"})
	if err != nil {
		return 0, err
	}
	if err := q.CreateLegacyProvider(ctx, registrydb.CreateLegacyProviderParams{
		Slug: slug, Name: host, RequestPolicy: policy,
	}); err != nil {
		return 0, err
	}
	return q.LegacyProviderID(ctx, slug)
}

func conflictsWithView(names []string, table string) bool {
	base := stateViewBase(table)
	for _, name := range names {
		if base == name || stateViewBase(name) == table {
			return true
		}
	}
	return false
}
