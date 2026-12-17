package migrations

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestAdditiveHistories(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6",
		postgres.WithDatabase("atlas"),
		postgres.WithUsername("fixture"),
		postgres.WithPassword("fixture"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := container.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	atlasURL, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	atlas, err := pgx.Connect(ctx, atlasURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = atlas.Close(ctx) }()
	if _, err := atlas.Exec(ctx, "CREATE DATABASE reference"); err != nil {
		t.Fatal(err)
	}
	referenceURL, err := url.Parse(atlasURL)
	if err != nil {
		t.Fatal(err)
	}
	referenceURL.Path = "/reference"
	ref, err := pgx.Connect(ctx, referenceURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ref.Close(ctx) }()
	if _, err := ref.Exec(ctx, `
		CREATE EXTENSION postgis;
		CREATE SCHEMA boundaries;
		CREATE TABLE boundaries.states (id int PRIMARY KEY, geom geometry(Point, 4326));
		INSERT INTO boundaries.states VALUES (1, ST_SetSRID(ST_Point(-97, 31), 4326));
		CREATE VIEW boundaries.states_tx AS SELECT * FROM boundaries.states;
		CREATE TABLE public.sources (id bigint PRIMARY KEY);
		INSERT INTO public.sources VALUES (15);
	`); err != nil {
		t.Fatal(err)
	}

	if err := Up(ctx, "reference", atlasURL); err == nil {
		t.Fatal("reference migrations accepted the atlas database")
	}
	for i := 0; i < 2; i++ {
		if err := Up(ctx, "atlas", atlasURL); err != nil {
			t.Fatal(err)
		}
		if err := Up(ctx, "reference", referenceURL.String()); err != nil {
			t.Fatal(err)
		}
	}
	var found bool
	if err := atlas.QueryRow(ctx, `
		SELECT to_regclass('public.atlas_goose_version') IS NOT NULL
		    AND to_regclass('atlas_etl.executions') IS NULL
		    AND PostGIS_Version() IS NOT NULL
	`).Scan(&found); err != nil || !found {
		t.Fatalf("unexpected operational migration state: %v, %v", found, err)
	}
	if err := ref.QueryRow(ctx, `
		SELECT to_regclass('public.atlas_goose_version') IS NOT NULL
		    AND to_regclass('atlas_jobs.river_job') IS NOT NULL
		    AND to_regclass('atlas_iam_jobs.river_job') IS NOT NULL
		    AND to_regclass('atlas_etl.executions') IS NOT NULL
		    AND (SELECT ST_SRID(geom) FROM boundaries.states_tx WHERE id = 1) = 4326
		    AND EXISTS (SELECT 1 FROM public.sources WHERE id = 15)
	`).Scan(&found); err != nil || !found {
		t.Fatalf("unexpected reference migration state: %v, %v", found, err)
	}
}
