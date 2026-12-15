package migrations

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestLegacyHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	db, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase(Reference), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := db.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	dsn, err := db.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	// Python's public model has no mode or load ID on a source check.
	_, err = conn.Exec(ctx, `
 CREATE TABLE public.load_runs (
     id bigint PRIMARY KEY, layer text NOT NULL, state text NOT NULL, federal_only boolean NOT NULL,
     status text NOT NULL, stage text, progress_done bigint, progress_total bigint,
     source_version text, rows_loaded integer, error text, started_at timestamptz NOT NULL,
     finished_at timestamptz, source_signature text
 );
 CREATE TABLE public.source_checks (
     id bigint PRIMARY KEY, layer text NOT NULL, state text NOT NULL, checked_at timestamptz NOT NULL,
     source_version text, update_available boolean NOT NULL, error text,
     installed_version text, source_signature text
 );
 INSERT INTO public.load_runs VALUES
     (42,'hydro.streams','TX',true,'succeeded',NULL,NULL,NULL,'a; b',71,NULL,'2024-02-03 05:00-06','2024-02-03 05:05-06','sig1,sig2'),
     (43,'hydro.streams','TX',false,'running','copying',32,100,NULL,NULL,NULL,now(),NULL,NULL),
     (44,'hydro.streams','IL',false,'failed',NULL,NULL,NULL,NULL,NULL,'private detail',now(),now(),NULL),
     (45,'hydro.streams','TX',false,'queued',NULL,NULL,NULL,NULL,NULL,NULL,now(),NULL,NULL),
     (46,'hydro.streams','TX',false,'canceled',NULL,NULL,NULL,NULL,NULL,NULL,now(),now(),NULL);
 INSERT INTO public.source_checks VALUES
     (42,'hydro.streams','TX','2024-02-03 05:06-06','a; c',true,NULL,'a; b','sig1,sig2'),
     (43,'hydro.streams','IL',now(),NULL,false,'private detail',NULL,NULL);
 CREATE ROLE history_reader;
 `)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Up(ctx, Reference, dsn); err != nil {
			t.Fatal(err)
		}
	}
	var ok bool
	err = conn.QueryRow(ctx, `
 SELECT (SELECT count(*) FROM atlas_etl.legacy_load_runs)=5
 AND (SELECT count(*) FROM atlas_etl.legacy_source_checks)=2
 AND EXISTS(SELECT FROM atlas_etl.legacy_load_runs WHERE legacy_load_id=42 AND federal_only
   AND layer='hydro.streams' AND state='TX' AND status='succeeded' AND source_version='a; b'
   AND rows_loaded=71 AND source_signature='sig1,sig2'
   AND started_at='2024-02-03 11:00+00' AND finished_at='2024-02-03 11:05+00')
 AND EXISTS(SELECT FROM atlas_etl.legacy_load_runs WHERE legacy_load_id=43 AND NOT federal_only
   AND stage='copying' AND progress_done=32 AND progress_total=100 AND source_signature IS NULL)
 AND EXISTS(SELECT FROM atlas_etl.legacy_load_runs WHERE legacy_load_id=44 AND has_error)
 AND EXISTS(SELECT FROM atlas_etl.legacy_source_checks WHERE legacy_check_id=42
   AND checked_at='2024-02-03 11:06+00' AND source_signature='sig1,sig2' AND update_available
   AND installed_version='a; b' AND source_version='a; c' AND NOT has_error)
 AND EXISTS(SELECT FROM atlas_etl.legacy_source_checks WHERE legacy_check_id=43
   AND has_error AND source_signature IS NULL AND installed_version IS NULL)
 AND (SELECT error='private detail' FROM public.source_checks WHERE id=43)
 AND (SELECT error='private detail' FROM public.load_runs WHERE id=44)
 AND NOT EXISTS(SELECT FROM information_schema.columns WHERE table_schema='atlas_etl'
   AND table_name IN ('legacy_source_checks','legacy_load_runs') AND column_name='error')
 AND NOT EXISTS(SELECT FROM atlas_etl.executions)
 AND NOT EXISTS(SELECT FROM atlas_etl.publications)
 AND NOT EXISTS(SELECT FROM atlas_etl.source_observations)
 AND NOT EXISTS(SELECT FROM atlas_jobs.river_job)
 `).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("legacy history mismatch: %v %v", ok, err)
	}
	if _, err := conn.Exec(ctx, "UPDATE atlas_etl.legacy_load_runs SET rows_loaded=0 WHERE legacy_load_id=42"); err == nil {
		t.Fatal("history view accepted writes")
	}
	_, err = conn.Exec(ctx, `
 GRANT USAGE ON SCHEMA atlas_etl TO history_reader;
 GRANT SELECT ON atlas_etl.legacy_load_runs,atlas_etl.legacy_source_checks TO history_reader;
 SET ROLE history_reader;
 `)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"SELECT * FROM atlas_etl.legacy_load_runs", "SELECT * FROM atlas_etl.legacy_source_checks"} {
		if _, err := conn.Exec(ctx, query); err == nil {
			t.Fatal("view bypassed legacy table privileges")
		}
	}
}
