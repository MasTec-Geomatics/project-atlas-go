package migrations

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestRoleGraph(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6",
		postgres.WithDatabase(Atlas), postgres.BasicWaitStrategies())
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
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := Up(ctx, Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	connect := func() *pgx.Conn {
		t.Helper()
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(context.Background()) })
		return conn
	}
	first, second := connect(), connect()
	checkGraphAudit(t, ctx, first)
	checkLastAdministrator(t, ctx, first, second)
}

func requireGraphState(t *testing.T, ctx context.Context, db *pgx.Conn, sql string) {
	t.Helper()
	var ok bool
	if err := db.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
		t.Fatalf("unexpected graph state: %v (%s)", err, sql)
	}
}

func expectSQLState(t *testing.T, err error, state string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != state {
		t.Fatalf("expected SQLSTATE %s, got %v", state, err)
	}
}

// IAM-4-U02/U03. Privileged direct writes must be attributed to the login
// even when that login cannot inspect or change the audit sink.
func checkGraphAudit(t *testing.T, ctx context.Context, db *pgx.Conn) {
	t.Helper()
	requireGraphState(t, ctx, db, `
		SELECT (SELECT count(*) FROM atlas_auth.permissions) = 20
		   AND (SELECT count(*) FROM atlas_auth.permissions WHERE administrative) = 7
		   AND (SELECT count(*) FROM atlas_auth.role_permissions WHERE role_id = 1) = 2
		   AND (SELECT count(*) FROM atlas_auth.role_permissions WHERE role_id = 2) = 13
		   AND (SELECT count(*) FROM atlas_auth.role_permissions WHERE role_id = 3) = 20
		   AND NOT EXISTS (TABLE atlas_auth.user_roles)
		   AND NOT EXISTS (TABLE atlas_auth.policy_activation)`)
	if _, err := db.Exec(ctx, `
		CREATE ROLE policy_runtime LOGIN;
		CREATE ROLE policy_writer LOGIN;
		GRANT USAGE ON SCHEMA atlas_auth TO policy_runtime, policy_writer;
		GRANT USAGE ON SCHEMA audit TO policy_runtime;
		GRANT SELECT ON ALL TABLES IN SCHEMA atlas_auth TO policy_runtime, policy_writer;
		GRANT INSERT, UPDATE ON atlas_auth.users, atlas_auth.roles, atlas_auth.external_identities TO policy_writer;
		GRANT INSERT, DELETE ON atlas_auth.user_roles, atlas_auth.role_permissions TO policy_writer;
		SET SESSION AUTHORIZATION policy_runtime;
	`); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE atlas_auth.roles SET name='canary'",
		"DELETE FROM atlas_auth.role_permissions",
		"DELETE FROM atlas_auth.user_roles",
		"UPDATE atlas_auth.users SET status='active'",
		"UPDATE atlas_auth.users SET authentication_cutoff=NULL",
		"UPDATE atlas_auth.external_identities SET retired_at=now()",
		"INSERT INTO atlas_auth.policy_activation DEFAULT VALUES",
		"UPDATE audit.iam_events SET outcome='success'",
		"DELETE FROM audit.iam_events",
	} {
		_, err := db.Exec(ctx, sql)
		expectSQLState(t, err, "42501")
	}
	if _, err := db.Exec(ctx, `
		RESET SESSION AUTHORIZATION;
		SET SESSION AUTHORIZATION policy_writer;
		SET LOCAL atlas.iam_correlation = '6e9651fc-68a2-4629-87c4-a69139a902bf';
		INSERT INTO atlas_auth.roles(name) VALUES ('canary-role');
		UPDATE atlas_auth.roles SET name='renamed' WHERE id=4;
		INSERT INTO atlas_auth.role_permissions VALUES (4,'use_application');
		DELETE FROM atlas_auth.role_permissions WHERE role_id=4;
		INSERT INTO atlas_auth.users (name,email,status) VALUES ('canary','canary@fixture.test','active');
		INSERT INTO atlas_auth.external_identities (user_id,issuer,subject) VALUES (1,'issuer','canary');
		INSERT INTO atlas_auth.user_roles VALUES (1,4);
		UPDATE atlas_auth.users SET status='inactive' WHERE id=1;
		UPDATE atlas_auth.users SET status='active' WHERE id=1;
		UPDATE atlas_auth.users SET authentication_cutoff=clock_timestamp() WHERE id=1;
		UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE user_id=1;
		RESET SESSION AUTHORIZATION;
	`); err != nil {
		t.Fatal(err)
	}
	requireGraphState(t, ctx, db, `
		SELECT NOT EXISTS (TABLE atlas_auth.user_roles)
		   AND (SELECT authentication_cutoff IS NOT NULL FROM atlas_auth.users WHERE id=1)
		   AND (SELECT bool_and(e::text NOT LIKE '%canary%'
		            AND correlation_id IS NOT DISTINCT FROM '6e9651fc-68a2-4629-87c4-a69139a902bf'
		            AND safe_changes ?& ARRAY['before','after'])
		           AND count(*) FILTER (WHERE action='roles.update') >= 1
		           AND count(*) FILTER (WHERE action='role_permissions.insert') = 1
		           AND count(*) FILTER (WHERE action='role_permissions.delete') = 1
		           AND count(*) FILTER (WHERE action='user_roles.insert') = 1
		           AND count(*) FILTER (WHERE action='user_roles.delete') = 1
		           AND count(*) FILTER (WHERE action='users.update' AND safe_changes#>>'{after,status}'='inactive') = 1
		           AND count(*) FILTER (WHERE action='users.update' AND safe_changes#>>'{after,cutoff}' IS NOT NULL) = 4
		           AND count(*) FILTER (WHERE action='external_identities.update') = 1
		        FROM audit.iam_events e WHERE service_principal='policy_writer')`)
	for _, stmt := range []string{
		"INSERT INTO atlas_auth.permissions(name) VALUES ('*')",
		"UPDATE atlas_auth.users SET authentication_cutoff=NULL",
		"INSERT INTO atlas_auth.policy_activation DEFAULT VALUES",
		"TRUNCATE atlas_auth.user_roles",
		"DELETE FROM atlas_auth.roles WHERE id=4",
	} {
		_, err := db.Exec(ctx, stmt)
		expectSQLState(t, err, "23514")
	}
	_, err := db.Exec(ctx, "INSERT INTO atlas_auth.role_permissions VALUES(4,'unknown')")
	expectSQLState(t, err, "23503")
	_, err = db.Exec(ctx, "BEGIN ISOLATION LEVEL REPEATABLE READ; UPDATE atlas_auth.roles SET name='changed' WHERE id=4")
	expectSQLState(t, err, "25000")
	if _, err := db.Exec(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
}

func checkLastAdministrator(t *testing.T, ctx context.Context, first, second *pgx.Conn) {
	t.Helper()
	if _, err := first.Exec(ctx, "INSERT INTO atlas_auth.bootstrap(user_id) VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	_, err := first.Exec(ctx, "INSERT INTO atlas_auth.policy_activation DEFAULT VALUES")
	expectSQLState(t, err, "23514")
	// IAM-4-C01. Each operation removes a different administrator. Exercise
	// all 25 fixed orderings against the same seal with fresh identities.
	changes := []struct{ name, sql string }{
		{"edit", "DELETE FROM atlas_auth.role_permissions WHERE role_id=(SELECT role_id FROM atlas_auth.user_roles WHERE user_id=$1) AND permission='manage_roles'"},
		{"retire", "UPDATE atlas_auth.roles SET retired_at=clock_timestamp() WHERE id=(SELECT role_id FROM atlas_auth.user_roles WHERE user_id=$1)"},
		{"unlink", "UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE user_id=$1"},
		{"deactivate", "UPDATE atlas_auth.users SET status='inactive' WHERE id=$1"},
		{"revoke", "DELETE FROM atlas_auth.user_roles WHERE user_id=$1"},
	}
	for _, a := range changes {
		for _, b := range changes {
			t.Run(a.name+"-then-"+b.name, func(t *testing.T) {
				if _, err := first.Exec(ctx, `
					DELETE FROM atlas_auth.user_roles;
					WITH employees AS (
						INSERT INTO atlas_auth.users (name,email,status)
						SELECT 'employee','mail','active' FROM generate_series(1,2)
						RETURNING id
					) INSERT INTO atlas_auth.external_identities(user_id,issuer,subject)
						SELECT id,'issuer',id::text FROM employees;
					INSERT INTO atlas_auth.roles(name)
						SELECT id::text FROM atlas_auth.users u ORDER BY u.id DESC LIMIT 2;
					INSERT INTO atlas_auth.role_permissions
						SELECT r.id,p.permission FROM (SELECT id FROM atlas_auth.roles ORDER BY id DESC LIMIT 2) r
						CROSS JOIN atlas_auth.role_permissions p WHERE p.role_id=3;
					INSERT INTO atlas_auth.user_roles
						SELECT u.id,r.id FROM atlas_auth.users u JOIN atlas_auth.roles r ON r.name=u.id::text
						ORDER BY u.id DESC LIMIT 2;
					INSERT INTO atlas_auth.policy_activation DEFAULT VALUES ON CONFLICT DO NOTHING;
				`); err != nil {
					t.Fatal(err)
				}
				var one, two int64
				if err := first.QueryRow(ctx, "SELECT min(user_id),max(user_id) FROM atlas_auth.user_roles").Scan(&one, &two); err != nil {
					t.Fatal(err)
				}
				raceGraphChanges(t, ctx, first, second, one, two, a.sql, b.sql)
			})
		}
	}
	for _, stmt := range []string{
		"UPDATE atlas_auth.users SET authentication_cutoff='-infinity' WHERE atlas_auth.full_admin(id)",
		"UPDATE atlas_auth.users SET authentication_cutoff='infinity' WHERE atlas_auth.full_admin(id)",
		"DELETE FROM atlas_auth.policy_activation",
		"UPDATE atlas_auth.policy_activation SET singleton=false",
		"TRUNCATE atlas_auth.policy_activation",
		"INSERT INTO atlas_auth.reference_roles VALUES('issuer','old','admin',now(),'legacy')",
		"UPDATE atlas_auth.reference_roles SET role='viewer'",
		"DELETE FROM atlas_auth.reference_roles",
	} {
		_, err := first.Exec(ctx, stmt)
		expectSQLState(t, err, "23514")
	}
}

func raceGraphChanges(t *testing.T, ctx context.Context, first, second *pgx.Conn, one, two int64, a, b string) {
	t.Helper()
	wait, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	tx, err := first.Begin(wait)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if tag, err := tx.Exec(wait, a, one); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("first mutation: %v %v", tag, err)
	}
	pid := int32(second.PgConn().PID())
	done := make(chan error, 1)
	go func() { _, err := second.Exec(wait, b, two); done <- err }()
	for {
		var blocked bool
		if err := tx.QueryRow(wait, "SELECT pg_backend_pid() = ANY(pg_blocking_pids($1))", pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("second mutation did not wait: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	if err := tx.Commit(wait); err != nil {
		t.Fatal(err)
	}
	expectSQLState(t, <-done, "23514")
	var retained bool
	if err := first.QueryRow(ctx, "SELECT NOT atlas_auth.full_admin($1) AND atlas_auth.full_admin($2)", one, two).Scan(&retained); err != nil || !retained {
		t.Fatalf("administrator invariant: %v", err)
	}
}
