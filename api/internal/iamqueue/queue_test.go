package iamqueue

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestIAMQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	c, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Terminate(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	dsn, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool := func(dsn string) *pgxpool.Pool {
		p, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	owner := pool(dsn)
	defer owner.Close()
	exec := func(db *pgxpool.Pool, s string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, s, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(owner, "CREATE DATABASE reference")
	password := rand.Text()
	t.Setenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD", rand.Text())
	exec(owner, "CREATE ROLE atlas_iam_worker LOGIN PASSWORD $1;CREATE ROLE atlas_iam_executor; CREATE ROLE atlas_etl_worker; CREATE ROLE atlas_api; CREATE ROLE atlas_iam;CREATE ROLE atlas_iam_authority; CREATE ROLE atlas_iam_worker_authority LOGIN PASSWORD $2", pgx.QueryExecModeSimpleProtocol, password, os.Getenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD"))
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/reference"
	if err := migrations.Up(ctx, "atlas", dsn); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, "reference", u.String()); err != nil {
		t.Fatal(err)
	}
	ref := pool(u.String())
	defer ref.Close()
	grants := func(db *pgxpool.Pool, name string) {
		b, err := os.ReadFile("../../../deploy/local/" + name + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(db, string(b))
	}
	grants(owner, "atlas-grants")
	grants(owner, "iam-control")
	grants(ref, "worker-grants")
	exec(ref, "INSERT INTO atlas_jobs.river_job(kind,queue,args,max_attempts) VALUES ('atlas_iam_v1','iam','{}',1)")
	u.User = url.UserPassword("atlas_iam_worker", password)
	jobs := pool(u.String())
	defer jobs.Close()
	u.Path = "/atlas"
	atlas := pool(u.String())
	defer atlas.Close()
	if _, err := jobs.Exec(ctx, "SELECT * FROM atlas_jobs.river_job"); err == nil {
		t.Fatal("IAM consumed ETL data")
	}
	client, err := newClient(jobs, atlas, func(context.Context, dbtarget.Request) (dbtarget.Observation, error) {
		t.Error("forged job reached target")
		return dbtarget.Observation{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const id = "17089c0c-4d94-4e3a-8bbf-491234d2171b"
	for range 2 {
		if err := enqueue(ctx, client, dbaccess.Job{OperationID: id, Urgent: true}); err != nil {
			t.Fatal(err)
		}
	}
	var ok bool
	if err := ref.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(kind='atlas_iam_v1' AND queue='iam' AND priority=1 AND args=jsonb_build_object('operation_id',$1::text)) FROM atlas_iam_jobs.river_job`, id).Scan(&ok); err != nil || !ok {
		t.Fatal("unexpected payload or duplicate", err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.StopAndCancel(ctx); err != nil {
			t.Error(err)
		}
	}()
	for range 150 {
		if err := ref.QueryRow(ctx, `SELECT EXISTS(SELECT FROM atlas_iam_jobs.river_job WHERE state='completed') AND EXISTS(SELECT FROM atlas_jobs.river_job WHERE state='available')`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		t.Fatal("worker did not finish isolated job")
	}
	if err := owner.QueryRow(ctx, "SELECT count(*)=1 FROM audit.iam_events WHERE reason_code='unknown_operation' AND correlation_id=$1", id).Scan(&ok); err != nil || !ok {
		t.Fatal("missing denial", err)
	}
}
