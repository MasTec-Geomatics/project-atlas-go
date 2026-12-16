package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

type policySession struct{ Subject }

func (v policySession) Verify(_ context.Context, token string) (Subject, error) {
	if token != "canary-credential" {
		return Subject{}, ErrUnauthenticated
	}
	return v.Subject, nil
}

func TestRoleAuthorization(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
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
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO atlas_auth.users(name,email,status)
 SELECT s, s||'@example.org','active' FROM unnest(ARRAY['owner','standard','maintainer','custom','legacy']) s;
 INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'issuer',name FROM atlas_auth.users;
 INSERT INTO atlas_auth.reference_roles(issuer,subject,role,granted_by) VALUES('issuer','legacy','admin','fixture');
 INSERT INTO atlas_auth.bootstrap(user_id) VALUES(1);`)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	exec(`CREATE ROLE reader_fixture;
 GRANT USAGE ON SCHEMA atlas_auth,audit TO reader_fixture;
 GRANT SELECT ON atlas_auth.users,atlas_auth.external_identities TO reader_fixture;
 GRANT EXECUTE ON FUNCTION audit.deny_permission(bigint,text,text) TO reader_fixture;`)
	cfg.ConnConfig.RuntimeParams["role"] = "reader_fixture"
	reader, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	session := func(name string, at time.Time) Authorizer {
		return NewAuthorizer(policySession{Subject{Issuer: "issuer", Subject: name, AuthenticatedAt: at, ExpiresAt: time.Now().Add(time.Minute)}}, reader)
	}
	check := func(a Authorizer, p Permission, want error) {
		t.Helper()
		got, err := a.Check(ctx, "Bearer canary-credential", p)
		if !errors.Is(err, want) || (want == nil) != (got.EmployeeID > 0) {
			t.Fatalf("%s: employee %d error %v, want %v", p, got.EmployeeID, err, want)
		}
	}
	exec(`GRANT SELECT ON atlas_auth.policy_activation,atlas_auth.effective_permissions TO reader_fixture;
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3),(2,1),(3,2);`)
	now := time.Now()
	admin, standard, maintainer := session("owner", now), session("standard", now), session("maintainer", now)
	check(admin, ViewReference, ErrForbidden)
	exec("INSERT INTO atlas_auth.policy_activation DEFAULT VALUES")
	check(session("legacy", now), ViewReference, ErrForbidden)
	check(standard, "view_profile", nil)
	check(maintainer, ManageRegistry, ErrForbidden)
	check(admin, ManageRegistry, nil)
	// The session may expire after the verifier returns but before the lookup finishes.
	check(NewAuthorizer(policySession{Subject{Issuer: "issuer", Subject: "owner", ExpiresAt: time.Now().Add(-time.Second)}}, reader), ViewReference, ErrUnauthenticated)
	check(admin, "*", ErrForbidden)
	check(admin, "future_action", ErrForbidden)
	exec("INSERT INTO atlas_auth.permissions(name) VALUES ('future_action')")
	check(admin, "future_action", ErrForbidden)
	exec(`INSERT INTO atlas_auth.roles(name) VALUES('one'),('two');
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(4,4),(4,5)`)
	custom := session("custom", now)
	// A renamed custom role cannot pick up administrative authority by label.
	exec("UPDATE atlas_auth.roles SET name='Former admin',version=version+1 WHERE id=3")
	exec("UPDATE atlas_auth.roles SET name='Admin',version=version+1 WHERE id=4")
	check(custom, ManageRegistry, ErrForbidden)
	check(admin, ManageRegistry, nil)
	exec("INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES(4,'future_action')")
	check(custom, "future_action", nil)
	exec("DELETE FROM atlas_auth.role_permissions WHERE role_id=4")
	actions := []Permission{ViewReference, "submit_loads", "cancel_loads", "retry_loads", "inspect_sources", "check_sources", "import_sources", "edit_sources", "rollback_sources", "schedule_loads", "publish_reference"}
	for _, grant := range actions {
		check(standard, grant, ErrForbidden)
		check(maintainer, grant, nil)
		check(admin, grant, nil)
		exec("INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES(4,$1)", grant)
		for _, action := range actions {
			var want error
			if action != grant {
				want = ErrForbidden
			}
			check(custom, action, want)
		}
		exec("DELETE FROM atlas_auth.role_permissions WHERE role_id=4")
	}
	exec(`INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES(4,'view_reference'),(5,'cancel_loads')`)
	check(custom, ViewReference, nil)
	check(custom, "cancel_loads", nil)
	exec("DELETE FROM atlas_auth.user_roles WHERE role_id=4")
	check(custom, ViewReference, ErrForbidden)
	check(custom, "cancel_loads", nil)
	exec("UPDATE atlas_auth.roles SET retired_at=clock_timestamp() WHERE id=5")
	check(custom, "cancel_loads", ErrForbidden)
	exec("UPDATE atlas_auth.users SET status='inactive' WHERE id=3")
	check(maintainer, ViewReference, ErrUnauthenticated)
	exec("UPDATE atlas_auth.users SET status='active' WHERE id=3")
	check(session("maintainer", time.Now()), ViewReference, ErrForbidden)
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(3,2)")
	check(maintainer, ViewReference, ErrUnauthenticated)
	check(session("maintainer", time.Time{}), ViewReference, ErrUnauthenticated)
	check(session("maintainer", time.Now()), ViewReference, nil)
	if _, err := admin.Check(ctx, "Bearer invalid-canary", ViewReference); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT bool_or(actor_id=2 AND outcome='denied') AND
 bool_or(actor_kind='unauthenticated' AND outcome='denied') AND
 bool_and(e::text NOT LIKE '%canary%') FROM audit.iam_events e`).Scan(&ok); err != nil || !ok {
		t.Fatalf("unsafe or missing denial evidence: %v", err)
	}
	if _, err := reader.Exec(ctx, "UPDATE audit.iam_events SET outcome='success'"); err == nil {
		t.Fatal("runtime can rewrite audit evidence")
	}
	if _, err := reader.Exec(ctx, "INSERT INTO audit.iam_events(actor_kind,target_type,target_id,action,outcome) VALUES('unauthenticated','role','3','grant','success')"); err == nil {
		t.Fatal("runtime can forge a successful grant")
	}
	exec("UPDATE atlas_auth.users SET authentication_cutoff='infinity' WHERE id=3")
	check(session("maintainer", time.Now()), ViewReference, ErrUnauthenticated)
	exec("REVOKE EXECUTE ON FUNCTION audit.deny_permission(bigint,text,text) FROM reader_fixture")
	check(standard, ViewReference, ErrUnavailable)
	exec("GRANT EXECUTE ON FUNCTION audit.deny_permission(bigint,text,text) TO reader_fixture")
	exec("REVOKE SELECT ON atlas_auth.effective_permissions FROM reader_fixture")
	check(admin, ViewReference, ErrUnavailable)
}

func TestSessionCurrent(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		authenticated time.Time
		cutoff        pgtype.Timestamptz
		want          bool
	}{
		{time.Time{}, pgtype.Timestamptz{}, true},
		{time.Time{}, pgtype.Timestamptz{Valid: true}, false},
		{now, pgtype.Timestamptz{Time: now, Valid: true}, true},
		{now, pgtype.Timestamptz{Time: now.Add(time.Second), Valid: true}, false},
		{now, pgtype.Timestamptz{Valid: true, InfinityModifier: pgtype.Infinity}, false},
		{now, pgtype.Timestamptz{Valid: true, InfinityModifier: pgtype.NegativeInfinity}, false},
	} {
		if SessionCurrent(tc.authenticated, tc.cutoff) != tc.want {
			t.Errorf("authentication %v cutoff %v want %v", tc.authenticated, tc.cutoff, tc.want)
		}
	}
}
