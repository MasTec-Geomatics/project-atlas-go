package migrations

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	dbdiag "github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

//go:embed atlas/*.sql reference/*.sql
var migrationFiles embed.FS

const (
	Atlas        = "atlas"
	Reference    = "reference"
	IAMJobSchema = "atlas_iam_jobs"
	JobSchema    = "atlas_jobs"
)

func Up(ctx context.Context, database, dsn string) error {
	if database != Atlas && database != Reference {
		return errors.New("migration target must be atlas or reference")
	}
	if dsn == "" {
		return fmt.Errorf("%s migration database URL is required", database)
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("invalid %s migration database URL", database)
	}
	db := stdlib.OpenDB(*config)
	defer func() { _ = db.Close() }()
	var actual string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&actual); err != nil {
		return fmt.Errorf("connect to %s migration database: %s", database, dbdiag.FailureKind(err))
	}
	if actual != database {
		return fmt.Errorf("migration URL must target the %s database", database)
	}

	files, err := fs.Sub(migrationFiles, database)
	if err != nil {
		return err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files,
		goose.WithSessionLocker(locker), goose.WithTableName("atlas_goose_version"))
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply %s migrations: %s", database, migrationFailure(err))
	}
	if database == Reference {
		return migrateRiver(ctx, dsn)
	}
	return nil
}

func migrateRiver(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open River migration pool: %s", dbdiag.FailureKind(err))
	}
	defer pool.Close()
	// Keep the deployment lock on a separate session while River manages its own transactions.
	session, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open River migration lock session: %s", dbdiag.FailureKind(err))
	}
	defer func() { _ = session.Close(context.Background()) }()
	if _, err := session.Exec(ctx, "SELECT pg_advisory_lock(804732691204::bigint)"); err != nil {
		return fmt.Errorf("acquire River migration lock: %s", dbdiag.FailureKind(err))
	}
	for _, schema := range []string{JobSchema, IAMJobSchema} {
		migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Schema: schema})
		if err != nil {
			return err
		}
		if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
			return fmt.Errorf("apply River migrations: %s", dbdiag.FailureKind(err))
		}
	}
	return nil
}

func migrationFailure(err error) string {
	var partial *goose.PartialError
	if errors.As(err, &partial) && partial.Failed != nil && partial.Failed.Source != nil {
		return fmt.Sprintf("version %d: %s", partial.Failed.Source.Version, dbdiag.FailureKind(err))
	}
	for _, category := range []error{goose.ErrVersionNotFound, goose.ErrAlreadyApplied, goose.ErrNotApplied, goose.ErrNoMigrations} {
		if errors.Is(err, category) {
			return category.Error()
		}
	}
	return dbdiag.FailureKind(err)
}
