package registry

import (
	"context"
	"errors"
	"slices"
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
	t.Run("web source import", func(t *testing.T) { testImportSources(t, ctx, store) })
	t.Run("edits wait for import", func(t *testing.T) { testImportEdit(t, ctx, store) })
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

func testImportSources(t *testing.T, ctx context.Context, store Store) {
	first := LegacySource{Layer: "hydro.fixture", URL: "https://data.example.org/file", AccessType: "file", Format: "GPKG", Enabled: true}
	second := first
	second.SourceLayer = "alternate"
	other := first
	other.URL = "https://unregistered.example.org/data"
	check := func(apply bool, sources []LegacySource, want ...string) {
		t.Helper()
		got, err := store.ImportSources(ctx, "web-admin", sources, apply)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("apply=%t got %v, %v, want %v", apply, got, err, want)
		}
	}
	check(false, []LegacySource{first, second, first}, "new", "new", "unchanged")
	check(true, []LegacySource{first, other}, "new", "invalid")
	other = first
	other.Layer += "_tx"
	check(true, []LegacySource{first, other}, "new", "conflict")
	other = first
	other.Heavy = true
	check(true, []LegacySource{first, other}, "new", "conflict")
	var count int
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM atlas_etl.datasets WHERE publication_table='fixture'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("preview or rejected batch created a dataset: %d, %v", count, err)
	}
	type result struct {
		rows []string
		err  error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			rows, err := store.ImportSources(ctx, "web-admin", []LegacySource{first, second}, true)
			results <- result{rows, err}
		}()
	}
	a, b := <-results, <-results
	if slices.Equal(a.rows, []string{"unchanged", "unchanged"}) {
		a, b = b, a
	}
	if a.err != nil || b.err != nil || !slices.Equal(a.rows, []string{"new", "new"}) || !slices.Equal(b.rows, []string{"unchanged", "unchanged"}) {
		t.Fatalf("concurrent imports: %+v, %+v", a, b)
	}
	first.ClipToState = true // The web export includes the effective federal clipping policy.
	check(true, []LegacySource{first, other}, "unchanged", "conflict")
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM atlas_etl.source_revisions WHERE revision_author='web-admin'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("expected two audited revisions, got %d, %v", count, err)
	}
}

func testImportEdit(t *testing.T, ctx context.Context, store Store) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	entry := LegacySource{Layer: "hydro.edit", URL: "https://data.example.org/old", AccessType: "file", Format: "GPKG"}
	source, err := store.CreateCompatible(ctx, "admin", entry)
	if err != nil {
		t.Fatal(err)
	}

	// Pause the real import at the dataset INSERT, after its conflict check.
	gate, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(ctx) }()
	if _, err := gate.Exec(ctx, "LOCK TABLE atlas_etl.datasets IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	waitForBlock := func(kind string, done <-chan error) {
		t.Helper()
		for {
			var waiting bool
			if err := gate.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_locks WHERE locktype = $1 AND NOT granted)", kind).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				return
			}
			select {
			case err := <-done:
				t.Fatalf("operation completed before import released its locks: %v", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	entry.URL = "https://data.example.org/new"
	imported := make(chan error, 1)
	go func() {
		rows, err := store.ImportSources(ctx, "importer", []LegacySource{entry}, true)
		if err == nil && !slices.Equal(rows, []string{"new"}) {
			err = errors.New("expected one new source")
		}
		imported <- err
	}()
	waitForBlock("relation", imported)
	// Editing the old source to match the incoming URL with a different
	// enabled flag would turn the import's new row into a conflict.
	edited := make(chan error, 1)
	go func() {
		config := source.Revision.Config
		config.Endpoint = entry.URL
		_, err := store.Revise(ctx, "editor", source.Revision.SourceID, source.Revision.ID, nil, true, config)
		edited <- err
	}()
	waitForBlock("advisory", edited)
	if _, err := gate.Exec(ctx, "SELECT id FROM atlas_etl.sources WHERE id=$1 FOR UPDATE NOWAIT", source.Revision.SourceID); err != nil {
		t.Fatalf("edit acquired source row before catalog lock: %v", err)
	}
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(<-imported, <-edited); err != nil {
		t.Fatal(err)
	}
}
