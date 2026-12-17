package migrations

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Replay the expansion from both pre-IAM snapshots. The legacy grant history
// must survive without inferring a single employee or link from it.
func TestIdentityMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	db, err := postgres.Run(ctx, "postgis/postgis:18-3.6",
		postgres.WithDatabase(Atlas), postgres.WithSQLDriver("pgx"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := db.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	dsn, err := db.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Sub(migrationFiles, Atlas)
	if err != nil {
		t.Fatal(err)
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB := stdlib.OpenDB(*config)
	defer func() { _ = sqlDB.Close() }()
	sqlDB.SetMaxIdleConns(0) // PostgreSQL needs an idle database to take a snapshot.
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files, goose.WithTableName("atlas_goose_version"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	history := func() string {
		t.Helper()
		var value string
		if err := sqlDB.QueryRowContext(ctx, `
			SELECT coalesce(jsonb_agg(r ORDER BY issuer, subject, role), '[]')::text
			FROM atlas_auth.reference_roles r
		`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	for _, populated := range []bool{false, true} {
		if populated {
			if _, err := sqlDB.ExecContext(ctx, `
				INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by)
				VALUES ('issuer', 'person', 'viewer', 'legacy'), ('issuer', 'person', 'operator', 'legacy')
			`); err != nil {
				t.Fatal(err)
			}
		}
		before := history()
		if err := db.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		for attempt := range 2 {
			if attempt > 0 {
				if err := db.Restore(ctx); err != nil {
					t.Fatal(err)
				}
			}
			version, err := provider.GetDBVersion(ctx)
			if err != nil || version != 2 || history() != before {
				t.Fatalf("pre-IAM snapshot mismatch at version %d: %v", version, err)
			}
			if err := Up(ctx, Atlas, dsn); err != nil {
				t.Fatal(err)
			}
			if results, err := provider.Up(ctx); err != nil || len(results) != 0 {
				t.Fatalf("repeat migration made changes: %v, %v", results, err)
			}
			var empty bool
			err = sqlDB.QueryRowContext(ctx, `
				SELECT NOT EXISTS (SELECT FROM atlas_auth.users)
				   AND NOT EXISTS (SELECT FROM atlas_auth.external_identities)
				   AND NOT EXISTS (SELECT FROM atlas_auth.bootstrap)
				   AND NOT EXISTS (SELECT FROM audit.iam_events)
			`).Scan(&empty)
			if err != nil || !empty || history() != before {
				t.Fatalf("identity expansion altered legacy state or seeded access: %v", err)
			}
		}
		if !populated {
			if err := db.Restore(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	checkIdentityConstraints(t, ctx, conn)
	checkDirectAudit(t, ctx, conn)
	if err := conn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, `
        INSERT INTO atlas_auth.users(name,email,status)
          SELECT 'u'||i, 'private@example.test', 'active' FROM generate_series(1,4) i;
        INSERT INTO atlas_auth.database_operations(user_id,generation,action,desired,desired_group,urgent,current_intent)
          VALUES(2,1,'disable','disabled','',true,true),(3,1,'disable','disabled','',true,false);
        UPDATE atlas_auth.users SET status='inactive';
        UPDATE atlas_auth.database_suspensions SET state='confirmed' WHERE user_id=4;
    `); err != nil {
		t.Fatal(err)
	}
	if err := Up(ctx, Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	var migrated bool
	err = sqlDB.QueryRowContext(ctx, `
        SELECT count(*) FILTER (WHERE user_id IN (1,4) AND kind='database_suspension' AND state='not_applicable')=2
        AND count(*) FILTER (WHERE user_id IN (2,3) AND kind='database_suspension' AND state='pending')=2
        AND count(*) FILTER (WHERE kind='provider_revocation' AND state='pending')=4
        FROM atlas_auth.external_effects
    `).Scan(&migrated)
	if err != nil || !migrated {
		t.Fatalf("suspension upgrade lost evidence: %v", err)
	}
}

func checkIdentityConstraints(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	if _, err := conn.Exec(ctx, `
		INSERT INTO atlas_auth.users (name, email, status)
		VALUES ('same', 'private@example.test', 'active'), ('same', 'private@example.test', 'pending');
		INSERT INTO atlas_auth.external_identities (user_id, issuer, subject)
		VALUES (1, 'issuer', 'secret-subject'), (2, 'other', 'secret-subject');
		UPDATE atlas_auth.external_identities SET retired_at = now() WHERE user_id = 1;
		INSERT INTO atlas_auth.bootstrap (user_id) VALUES (1);
	`); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"UPDATE atlas_auth.users SET status = 'other'",
		"DELETE FROM atlas_auth.users",
		"UPDATE atlas_auth.external_identities SET issuer = 'other' WHERE user_id = 2",
		"UPDATE atlas_auth.external_identities SET subject = 'other', retired_at = now() WHERE user_id = 2",
		"UPDATE atlas_auth.external_identities SET user_id = 2 WHERE user_id = 1",
		"UPDATE atlas_auth.external_identities SET retired_at = NULL WHERE user_id = 1",
		"INSERT INTO atlas_auth.external_identities (user_id,issuer,subject) VALUES (2,'issuer','secret-subject')",
		"DELETE FROM atlas_auth.external_identities",
		"DELETE FROM atlas_auth.bootstrap",
		"INSERT INTO atlas_auth.bootstrap (user_id) VALUES (2)",
		"UPDATE audit.iam_events SET reason_code = 'altered'",
		"DELETE FROM audit.iam_events",
		"TRUNCATE audit.iam_events",
		"TRUNCATE atlas_auth.reference_roles",
	} {
		if _, err := conn.Exec(ctx, stmt); err == nil {
			t.Errorf("unsafe change succeeded: %s", stmt)
		}
	}
	var safe bool
	err := conn.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE action = 'external_identities.update'
			AND service_principal = session_user AND target_id = '1') = 1
		    AND bool_and(e::text NOT LIKE '%secret-subject%' AND e::text NOT LIKE '%private@example.test%')
		FROM audit.iam_events e
	`).Scan(&safe)
	if err != nil || !safe {
		t.Fatalf("expected redacted and attributed database audit: %v", err)
	}
}

// A grant writer must be able to trigger an audit without the ability to
// forge, read or erase evidence. Use the actual SQL login as attribution.
func checkDirectAudit(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	if _, err := conn.Exec(ctx, `
		CREATE ROLE fixture_writer LOGIN;
		GRANT USAGE ON SCHEMA atlas_auth TO fixture_writer;
		GRANT SELECT, INSERT, UPDATE, DELETE ON atlas_auth.reference_roles TO fixture_writer;
		SET SESSION AUTHORIZATION fixture_writer;
		INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by)
		VALUES ('issuer', 'secret-subject', 'viewer', 'secret-grantor');
		UPDATE atlas_auth.reference_roles SET role = 'operator' WHERE subject = 'secret-subject';
		DELETE FROM atlas_auth.reference_roles WHERE subject = 'secret-subject';
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SELECT * FROM audit.iam_events"); err == nil {
		t.Fatal("direct grant writer could read audit records")
	}
	if _, err := conn.Exec(ctx, "RESET SESSION AUTHORIZATION"); err != nil {
		t.Fatal(err)
	}
	var safe bool
	err := conn.QueryRow(ctx, `
		SELECT count(*) = 3 AND count(DISTINCT target_id) = 1
			AND bool_and(e::text NOT LIKE '%secret-%')
			AND bool_or(safe_changes #>> '{before,role}' = 'viewer'
				AND safe_changes #>> '{after,role}' = 'operator')
		FROM audit.iam_events e WHERE service_principal = 'fixture_writer'
	`).Scan(&safe)
	if err != nil || !safe {
		t.Fatalf("expected attributed grant history without private fields: %v", err)
	}
}
