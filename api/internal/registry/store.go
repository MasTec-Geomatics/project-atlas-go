package registry

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry/registrydb"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrStaleRevision = errors.New("source changed since it was read")

type Revision struct {
	ID           int64
	SourceID     int64
	Number       int32
	Actor        string
	CreatedAt    time.Time
	Config       Config
	Fingerprint  [sha256.Size]byte
	State        *string
	Enabled      bool
	RestoredFrom int64
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) Store { return Store{pool: pool} }

func (s Store) Create(ctx context.Context, actor string, datasetID, providerID int64, state *string, enabled bool, config Config) (Revision, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Revision{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := registrydb.New(tx)
	id, err := queries.CreateSource(ctx, registrydb.CreateSourceParams{DatasetID: datasetID, ProviderID: providerID})
	if err != nil {
		return Revision{}, err
	}
	current, err := queries.LockSource(ctx, id)
	if err != nil {
		return Revision{}, err
	}
	revision, err := insertRevision(ctx, queries, id, current.RequestPolicy, Revision{
		Actor: actor, State: state, Enabled: enabled, Config: config,
	})
	if err != nil {
		return Revision{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Revision{}, err
	}
	return revision, nil
}

func (s Store) Revise(ctx context.Context, actor string, sourceID, expectedRevision int64, state *string, enabled bool, config Config) (Revision, error) {
	return s.change(ctx, sourceID, expectedRevision, Revision{
		Actor: actor, State: state, Enabled: enabled, Config: config,
	})
}

func (s Store) Rollback(ctx context.Context, actor string, sourceID, expectedRevision, toRevision int64) (Revision, error) {
	if toRevision <= 0 {
		return Revision{}, errors.New("a rollback revision is required")
	}
	return s.change(ctx, sourceID, expectedRevision, Revision{Actor: actor, RestoredFrom: toRevision})
}

func (s Store) change(ctx context.Context, id, expected int64, revision Revision) (Revision, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Revision{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := registrydb.New(tx)
	// Keep the import conflict check valid through commit. Take the catalog
	// lock before the source row, as web imports do.
	if err := q.LockDatasetNames(ctx); err != nil {
		return Revision{}, err
	}
	current, err := q.LockSource(ctx, id)
	if err != nil {
		return Revision{}, err
	}
	if !current.ActiveRevisionID.Valid || current.ActiveRevisionID.Int64 != expected {
		return Revision{}, ErrStaleRevision
	}
	if revision.RestoredFrom > 0 {
		row, err := q.GetRevision(ctx, registrydb.GetRevisionParams{SourceID: id, ID: revision.RestoredFrom})
		if err != nil {
			return Revision{}, err
		}
		target, err := fromRow(row)
		if err != nil {
			return Revision{}, err
		}
		revision.Config, revision.State, revision.Enabled = target.Config, target.State, target.Enabled
	}
	updated, err := insertRevision(ctx, q, id, current.RequestPolicy, revision)
	if err != nil {
		return Revision{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Revision{}, err
	}
	return updated, nil
}

func (s Store) History(ctx context.Context, id int64) ([]Revision, error) {
	rows, err := registrydb.New(s.pool).SourceHistory(ctx, id)
	if err != nil {
		return nil, err
	}
	revisions := make([]Revision, 0, len(rows))
	for _, row := range rows {
		revision, err := fromRow(row)
		if err != nil {
			return nil, err
		}
		revisions = append(revisions, revision)
	}
	return revisions, nil
}

func insertRevision(ctx context.Context, q *registrydb.Queries, id int64, policy []byte, revision Revision) (Revision, error) {
	if strings.TrimSpace(revision.Actor) == "" {
		return Revision{}, errors.New("an authenticated revision author is required")
	}
	var state pgtype.Text
	if revision.State != nil {
		if _, valid := geography.Lookup(*revision.State); !valid {
			return Revision{}, errors.New("invalid source state")
		}
		state = pgtype.Text{String: *revision.State, Valid: true}
	}
	fingerprint, err := revision.Config.Fingerprint()
	if err != nil {
		return Revision{}, err
	}
	if err := checkProviderHost(revision.Config, policy); err != nil {
		return Revision{}, fmt.Errorf("%w: %v", ErrSourceConfiguration, err)
	}
	config, err := json.Marshal(revision.Config)
	if err != nil {
		return Revision{}, err
	}
	row, err := q.InsertRevision(ctx, registrydb.InsertRevisionParams{
		SourceID: id, Actor: revision.Actor, Configuration: config, Fingerprint: fingerprint[:],
		State: state, Enabled: revision.Enabled,
		RestoredFrom: pgtype.Int8{Int64: revision.RestoredFrom, Valid: revision.RestoredFrom > 0},
	})
	if err != nil {
		return Revision{}, err
	}
	if err := q.SetActiveRevision(ctx, registrydb.SetActiveRevisionParams{
		ID: id, ActiveRevisionID: pgtype.Int8{Int64: row.ID, Valid: true},
	}); err != nil {
		return Revision{}, err
	}
	return fromRow(row)
}

func checkProviderHost(config Config, policy []byte) error {
	var provider struct {
		AllowedHosts []string `json:"allowed_hosts"`
	}
	if err := json.Unmarshal(policy, &provider); err != nil {
		return errors.New("invalid provider request policy")
	}
	resolved, err := config.resolve("TX", "48", "201")
	if err != nil {
		return err
	}
	endpoint, err := url.Parse(resolved.Endpoint)
	if err != nil {
		return errors.New("invalid provider endpoint")
	}
	if !slices.ContainsFunc(provider.AllowedHosts, func(host string) bool { return strings.EqualFold(host, endpoint.Hostname()) }) {
		return errors.New("endpoint hostname is outside the provider policy")
	}
	return nil
}

func fromRow(row registrydb.AtlasEtlSourceRevision) (Revision, error) {
	value := Revision{
		ID: row.ID, SourceID: row.SourceID, Number: row.RevisionNumber, Actor: row.RevisionAuthor,
		CreatedAt: row.CreatedAt.Time, Enabled: row.Enabled, RestoredFrom: row.RestoredFrom.Int64,
		Fingerprint: [sha256.Size]byte(row.RetrievalFingerprint),
	}
	if row.State.Valid {
		value.State = &row.State.String
	}
	if err := json.Unmarshal(row.Configuration, &value.Config); err != nil {
		return Revision{}, errors.New("invalid stored source configuration")
	}
	return value, nil
}
