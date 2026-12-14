package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestSourceRevisionRollbackAndAudit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6",
		postgres.WithDatabase("reference"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := container.Terminate(ctx); err != nil {
			t.Error(err)
		}
	})
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, migrations.Reference, dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `
		INSERT INTO atlas_etl.datasets (publication_schema, publication_table) VALUES ('hydro','wetlands');
		INSERT INTO atlas_etl.providers (slug, name, request_policy)
		VALUES ('fixtures','Fixtures','{"allowed_hosts":["data.example.org"]}');
	`); err != nil {
		t.Fatal(err)
	}
	store := NewStore(pool)
	t.Run("publication names", func(t *testing.T) {
		candidate := LegacySource{ID: 1, Layer: "hydro.wetlands_tx", URL: "https://data.example.org/data", AccessType: "file", Format: "GPKG"}
		if _, err := store.CreateCompatible(ctx, "admin", candidate); !errors.Is(err, ErrSourceConfiguration) {
			t.Fatalf("create collision: %v", err)
		}
		if _, err := store.ImportLegacy(ctx, "admin", []LegacySource{candidate}); !errors.Is(err, ErrSourceConfiguration) {
			t.Fatalf("import collision: %v", err)
		}
		results := make(chan error, 2)
		for _, layer := range []string{"hydro.parcels", "hydro.parcels_tx"} {
			go func() {
				source := candidate
				source.Layer = layer
				_, err := store.CreateCompatible(ctx, "admin", source)
				results <- err
			}()
		}
		a, b := <-results, <-results
		if a != nil {
			a, b = b, a
		}
		if a != nil || !errors.Is(b, ErrSourceConfiguration) {
			t.Fatalf("concurrent publication name reservation: %v, %v", a, b)
		}
	})
	config := Config{Retrieval: Retrieval{Adapter: DirectHTTP, Endpoint: "https://data.example.org/data", Format: "GPKG"}}
	source, err := store.Create(ctx, "first-admin", 1, 1, nil, false, config)
	if err != nil {
		t.Fatal(err)
	}
	config.Endpoint = "https://data.example.org/version-2"
	second, err := store.Revise(ctx, "second-admin", source.SourceID, source.ID, nil, true, config)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Revise(ctx, "second-admin", source.SourceID, source.ID, nil, true, config)
	if !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("expected edit conflict: %v", err)
	}
	rolled, err := store.Rollback(ctx, "first-admin", source.SourceID, second.ID, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rolled.ID == source.ID || rolled.Number != 3 || rolled.Enabled ||
		rolled.Config.Endpoint != source.Config.Endpoint || rolled.Fingerprint != source.Fingerprint {
		t.Fatalf("unexpected rollback: %#v", rolled)
	}
	history, err := store.History(ctx, source.SourceID)
	if err != nil || len(history) != 3 ||
		history[0].Actor != "first-admin" || history[1].Actor != "second-admin" || history[0].RestoredFrom != source.ID {
		t.Fatalf("history differs from submitted changes: %#v %v", history, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE atlas_etl.source_revisions SET revision_author='other' WHERE id=$1", source.ID); err == nil {
		t.Fatal("existing revision was mutable")
	}

	catalog := []LegacySource{
		{ID: 80, Layer: "hydro.wetlands", URL: "https://data.example.org/catalog", AccessType: "file", Format: "GPKG", Enabled: false},
		{ID: 81, Layer: "boundaries.counties", URL: "https://data.example.org/counties", AccessType: "file", Format: "ESRI Shapefile", Enabled: true},
	}
	first, err := store.ImportLegacy(ctx, "fixture-import", catalog)
	if err != nil || first.Inserted != 2 {
		t.Fatalf("first import = %+v, err = %v", first, err)
	}
	again, err := store.ImportLegacy(ctx, "fixture-import", catalog)
	if err != nil || again.Existing != 2 || again.Inserted > 0 {
		t.Fatalf("repeated import = %+v, err = %v", again, err)
	}
	var enabled bool
	if err := pool.QueryRow(ctx, `
		SELECT r.enabled FROM atlas_etl.sources s JOIN atlas_etl.source_revisions r
		ON r.id = s.active_revision_id WHERE s.legacy_source_id = 80
	`).Scan(&enabled); err != nil || enabled {
		t.Fatalf("import changed disabled state: %v, err = %v", enabled, err)
	}

	if _, err := store.CreateCompatible(ctx, "admin", catalog[0]); err != nil {
		t.Errorf("unique provider became ambiguous after import: %v", err)
	}
	other := catalog[0]
	other.ID = 82
	other.URL = "https://new.example.org/file"
	if _, err := store.ImportLegacy(ctx, "admin", []LegacySource{other}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCompatible(ctx, "admin", other); err != nil {
		t.Errorf("new host: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO atlas_etl.providers (slug,name,request_policy) VALUES ('second','Second','{"allowed_hosts":["NEW.example.org"]}')`); err != nil {
		t.Fatal(err)
	}
	other.ID++
	if _, err := store.ImportLegacy(ctx, "admin", []LegacySource{other}); !errors.Is(err, ErrSourceConfiguration) {
		t.Errorf("ambiguous import: %v", err)
	}
}
