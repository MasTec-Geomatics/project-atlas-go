package spatial

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Rehearse inherited permissions in a disposable cluster. Roles are cluster-wide,
// so both restored databases have the original principals without exporting secrets.
func TestOGRLegacyGrantRestore(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute)
	defer stop()
	cluster, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("legacy"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := cluster.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	dsn, err := cluster.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid container address")
	}
	open := func(database string) *pgxpool.Pool {
		local := *address
		local.Path = "/" + database
		pool, err := pgxpool.New(ctx, local.String())
		if err != nil {
			t.Fatal("open isolated test database")
		}
		t.Cleanup(pool.Close)
		return pool
	}
	restore := func(from, to string) {
		t.Helper()
		for _, args := range [][]string{
			{"pg_dump", "-U", "postgres", "-Fc", "-f", "/tmp/fixture.dump", from},
			{"createdb", "-U", "postgres", "-T", "template0", to},
			{"pg_restore", "-U", "postgres", "--exit-on-error", "-d", to, "/tmp/fixture.dump"},
		} {
			code, _, err := cluster.Exec(ctx, args)
			if err != nil || code != 0 {
				t.Fatalf("%s failed with exit code %d: %v", args[0], code, err)
			}
		}
	}
	password := rand.Text()
	legacy := open("legacy")
	installGrantFixture(t, ctx, legacy, password)
	checkConsumer(t, ctx, legacy, "before")
	restore("legacy", "reference")
	reference := open("reference")
	if err := migrations.Up(ctx, migrations.Reference, reference.Config().ConnString()); err != nil {
		t.Fatal(err)
	}
	checkConsumer(t, ctx, reference, "before")
	refreshInheritedView(t, ctx, reference)
	checkConsumer(t, ctx, reference, "after")
	restore("reference", "recovered")
	recovered := open("recovered")
	checkConsumer(t, ctx, recovered, "after")
	t.Run("QGIS reads the restored state view", func(t *testing.T) {
		readWithQGIS(t, ctx, address, password)
	})
}

// The Python reference migration provisions default grants in these schemas.
var publicationSchemas = []string{"boundaries", "hydro", "cultural", "environment", "energy", "utilities", "land", "soils", "transportation", "storage"}

func installGrantFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, password string) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		CREATE ROLE reference_reader NOLOGIN;
		CREATE ROLE reference_maintainer NOLOGIN;
		CREATE ROLE fixture_consumer LOGIN IN ROLE reference_reader;
		CREATE SCHEMA staging;
		GRANT USAGE ON SCHEMA staging TO reference_reader,reference_maintainer;
		CREATE TABLE staging.private_input (id int);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "ALTER ROLE fixture_consumer PASSWORD $1", pgx.QueryExecModeSimpleProtocol, password); err != nil {
		t.Fatal("set disposable reader credentials")
	}
	for _, schema := range publicationSchemas {
		name := pgx.Identifier{schema}.Sanitize()
		if _, err := pool.Exec(ctx, `
			CREATE SCHEMA `+name+`;
			GRANT USAGE ON SCHEMA `+name+` TO reference_reader,reference_maintainer;
			ALTER DEFAULT PRIVILEGES IN SCHEMA `+name+` GRANT SELECT ON TABLES TO reference_reader;
			ALTER DEFAULT PRIVILEGES IN SCHEMA `+name+` GRANT SELECT,INSERT,UPDATE,DELETE ON TABLES TO reference_maintainer;
		`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `
		CREATE TABLE hydro.streams (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, state text NOT NULL,
		geom geometry(Point,4326), label text, private_note text
		);
		REVOKE SELECT ON hydro.streams FROM reference_reader;
		GRANT SELECT (id, state, geom, label) ON hydro.streams TO reference_reader;
		INSERT INTO hydro.streams(state,geom,label,private_note) VALUES
		('TX', ST_SetSRID(ST_Point(-99,31),4326),'before','restricted'),
		('OK', ST_SetSRID(ST_Point(-99,35),4326),'other','restricted');
		CREATE VIEW hydro.streams_tx AS SELECT id,geom,label FROM hydro.streams WHERE state='TX';
		CREATE VIEW public.downstream AS SELECT label FROM hydro.streams_tx;
		GRANT SELECT ON public.downstream TO reference_reader;
	`); err != nil {
		t.Fatal(err)
	}
}

func refreshInheritedView(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	// Approve the restored objects by their new OIDs. The inherited view must
	// retain its explicit projection when the provider introduces another field.
	if _, err := pool.Exec(ctx, `
		INSERT INTO atlas_etl.datasets(publication_schema,publication_table) VALUES('hydro','streams');
		INSERT INTO atlas_etl.executions(dataset_id,state,requested_by,configuration_snapshot,status,owner_attempt)
		VALUES (1,'TX','fixture','{}','running',1);
		INSERT INTO atlas_etl.publication_relations(dataset_id,relation_name,relation_oid)
		VALUES (1,'streams','hydro.streams'::regclass),(1,'streams_tx','hydro.streams_tx'::regclass);
	`); err != nil {
		t.Fatal(err)
	}
	const input = `{"type":"Feature","geometry":{"type":"Point","coordinates":[-97,30]},"properties":{"label":"after","private_note":"restricted","new_field":4}}`
	if _, err := Stage(ctx, pool, strings.NewReader(input), StageOptions{ExecutionID: 1, Attempt: 1, SourceOrdinal: 1}); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := PublishState(ctx, tx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func checkConsumer(t *testing.T, ctx context.Context, pool *pgxpool.Pool, label string) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, schema := range publicationSchemas {
		name := pgx.Identifier{schema, "future_probe"}.Sanitize()
		if _, err := tx.Exec(ctx, "CREATE TABLE "+name+" (id integer)"); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err := tx.QueryRow(ctx, `
			SELECT has_schema_privilege('fixture_consumer',$1,'USAGE')
			AND NOT has_schema_privilege('fixture_consumer',$1,'CREATE')
			AND has_schema_privilege('reference_maintainer',$1,'USAGE')
			AND has_table_privilege('fixture_consumer',$2,'SELECT')
			AND NOT has_table_privilege('fixture_consumer',$2,'INSERT, UPDATE, DELETE, TRUNCATE')
			AND (SELECT bool_and(has_table_privilege('reference_maintainer',$2,p))
			     FROM unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE']) p)
		`, schema, name).Scan(&ok); err != nil || !ok {
			t.Fatalf("unexpected default privileges for %s: %v", schema, err)
		}
	}
	var ok bool
	if err := tx.QueryRow(ctx, `
		SELECT has_schema_privilege('fixture_consumer','staging','USAGE')
		AND NOT has_table_privilege('fixture_consumer','staging.private_input','SELECT')
		AND NOT has_column_privilege('fixture_consumer','hydro.streams','private_note','SELECT')
		AND NOT has_table_privilege('fixture_consumer','hydro.streams_tx','UPDATE,INSERT,DELETE')
		AND has_column_privilege('reference_maintainer','hydro.streams','private_note','UPDATE')
		AND (SELECT array_agg(attname::text ORDER BY attnum)=ARRAY['id','geom','label']
		     FROM pg_attribute WHERE attrelid='hydro.streams_tx'::regclass AND attnum>0 AND NOT attisdropped)
	`).Scan(&ok); err != nil || !ok {
		t.Fatalf("unexpected restricted grants: %v", err)
	}
	if label == "after" {
		if err := tx.QueryRow(ctx, `
			SELECT NOT has_column_privilege('fixture_consumer','hydro.streams','new_field','SELECT')
			AND NOT has_schema_privilege('fixture_consumer','atlas_etl','USAGE')
			AND NOT has_schema_privilege('fixture_consumer','atlas_jobs','USAGE')
		`).Scan(&ok); err != nil || !ok {
			t.Fatalf("private fields or worker schemas exposed: %v", err)
		}
	}
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE fixture_consumer"); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*)=1 AND bool_and(label=$1 AND ST_SRID(geom)=4326) FROM hydro.streams_tx)
		AND (SELECT label=$1 FROM public.downstream)
		AND (SELECT label='other' FROM hydro.streams WHERE state='OK')
	`, label).Scan(&ok); err != nil || !ok {
		t.Fatalf("reader cannot consume the expected slice: %v", err)
	}
}

func readWithQGIS(t *testing.T, ctx context.Context, address *url.URL, password string) {
	bin, err := exec.LookPath("qgis_process")
	if err != nil {
		t.Skip("optional headless QGIS client unavailable")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "result.geojson")
	source := fmt.Sprintf(`postgres://dbname='recovered' host=%s port=%s user='fixture_consumer' sslmode=disable key='id' srid=4326 type=Point table="hydro"."streams_tx" (geom)`, address.Hostname(), address.Port())
	cmd := exec.CommandContext(ctx, bin, "--no-python", "--skip-loading-plugins", "run", "native:savefeatures", "--INPUT="+source, "--OUTPUT="+path)
	cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "QT_QPA_PLATFORM=offscreen", "PGPASSWORD=" + password, "PROJ_NETWORK=OFF"}
	if err := cmd.Run(); err != nil {
		t.Fatalf("QGIS export failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Features []struct {
			Properties map[string]any
			Geometry   struct{ Coordinates []float64 }
		}
	}
	if err := json.Unmarshal(data, &output); err != nil || len(output.Features) != 1 {
		t.Fatalf("unexpected QGIS export: %v", err)
	}
	feature := output.Features[0]
	coords := feature.Geometry.Coordinates
	if len(feature.Properties) != 2 || feature.Properties["id"] == nil || feature.Properties["label"] != "after" || len(coords) != 2 || coords[0] != -97 || coords[1] != 30 {
		t.Fatal("QGIS returned unexpected columns, label or coordinates")
	}
}
