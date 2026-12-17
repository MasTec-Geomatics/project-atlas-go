package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestPolicyChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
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
	owner, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(query string, args ...any) {
		t.Helper()
		var ok bool
		if err := owner.QueryRow(ctx, query, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("unexpected state %s: %v", query, err)
		}
	}
	exec(`
CREATE ROLE policy_writer;
CREATE ROLE policy_denials;
GRANT USAGE ON SCHEMA audit TO policy_denials;
GRANT EXECUTE ON FUNCTION audit.deny_policy(bigint,text,text,bigint,bigint,text,text) TO policy_denials;
GRANT USAGE ON SCHEMA atlas_auth, audit TO policy_writer;
GRANT SELECT ON atlas_auth.users, atlas_auth.external_identities, atlas_auth.permissions,
    atlas_auth.policy_activation, atlas_auth.effective_permissions TO policy_writer;
GRANT SELECT, INSERT ON atlas_auth.policy_receipts, atlas_auth.roles TO policy_writer;
GRANT UPDATE(name, retired_at) ON atlas_auth.roles TO policy_writer;
GRANT SELECT, INSERT, DELETE ON atlas_auth.role_permissions, atlas_auth.user_roles TO policy_writer;
GRANT INSERT ON audit.iam_events TO policy_writer;
INSERT INTO atlas_auth.users(name,email,status)
    SELECT 'user'||i, 'canary@example.test','active' FROM generate_series(1,5) i;
INSERT INTO atlas_auth.external_identities(user_id, issuer, subject)
    SELECT id, 'test', name FROM atlas_auth.users;
INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (1,3),(2,1),(3,2);
INSERT INTO atlas_auth.bootstrap(user_id) VALUES (1);
INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;`)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["role"] = "policy_writer"
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	denialConfig := cfg.Copy()
	denialConfig.ConnConfig.RuntimeParams["role"] = "policy_denials"
	denials, err := pgxpool.NewWithConfig(ctx, denialConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer denials.Close()
	deadline, _ := ctx.Deadline()
	admin := identity.Subject{Issuer: "test", Subject: "user1", EmployeeID: 1, AuthenticatedAt: time.Now(), ExpiresAt: deadline}
	change := func(actor identity.Subject, req Change, want error) Result {
		t.Helper()
		res, err := Apply(ctx, db, denials, actor, req)
		if !errors.Is(err, want) || (want == nil && (res.RoleID < 1 || res.Version < 1 || res.OperationID == "")) ||
			(want != nil && res != (Result{})) {
			t.Fatalf("change %s: %+v %v, want %v", req.Action, res, err, want)
		}
		return res
	}

	// IAM-4-C02, C03. A role editor needs full authority and cannot delegate
	// even a registered capability missing from their own effective set.
	exec(`INSERT INTO atlas_auth.permissions(name) VALUES ('future_capability')`)
	create := Change{Key: "canary-create", Action: Create, Name: "canary-custom", Permissions: []string{"view_reference"}}
	partial := admin
	partial.EmployeeID, partial.Subject = 2, "user2"
	change(partial, create, ErrDenied)
	for _, invalid := range []string{"*", "unknown", "future_capability"} {
		bad := create
		bad.Permissions = []string{invalid}
		change(admin, bad, ErrDenied)
	}
	first := change(admin, create, nil)
	if replay := change(admin, create, nil); replay != first {
		t.Fatal("duplicate create did not return the stored result")
	}
	wrong := admin
	wrong.Subject = partial.Subject
	change(wrong, create, ErrDenied)
	expired := admin
	expired.ExpiresAt = time.Now()
	change(expired, create, identity.ErrUnauthenticated)
	exec("UPDATE atlas_auth.users SET authentication_cutoff=clock_timestamp() WHERE id=1")
	change(admin, create, identity.ErrUnauthenticated)
	admin.AuthenticatedAt = time.Now()
	create.Name = "different"
	change(admin, create, ErrConflict)
	assert(`SELECT count(*)=1 FROM audit.iam_events WHERE actor_id=1 AND action='create_role' AND outcome='success' AND correlation_id=$1`, first.OperationID)
	assert(`SELECT count(*)>1 AND count(DISTINCT correlation_id)=1 FROM audit.iam_events WHERE correlation_id=$1`, first.OperationID)

	grant := Change{Key: "grant", Action: Assign, RoleID: first.RoleID, Version: first.Version, UserID: 1}
	change(admin, grant, ErrDenied)
	grant.UserID = 2
	applied := change(admin, grant, nil)
	if replay := change(admin, grant, nil); replay != applied {
		t.Fatal("duplicate grant")
	}
	assert(`SELECT count(*)=1 FROM audit.iam_events WHERE action='assign_role' AND actor_id=1 AND outcome='success' AND safe_changes->>'user_id'='2'`)
	assert(`SELECT count(*)=3 FROM atlas_auth.effective_permissions WHERE user_id=2`)

	edit := Change{Key: "edit", Action: Edit, RoleID: first.RoleID, Version: first.Version, Name: "updated", Permissions: []string{"check_sources"}}
	next := change(admin, edit, nil)
	if next.Version != first.Version+1 || change(admin, edit, nil) != next {
		t.Fatal("role edit did not advance exactly one version")
	}
	edit.Key = "stale"
	change(admin, edit, ErrConflict)
	assert(`SELECT count(*)=1 AND bool_and(permission='check_sources') FROM atlas_auth.role_permissions WHERE role_id=$1`, first.RoleID)

	// Editing a shared role cannot bypass the self-assignment rule.
	exec(`INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (1,$1)`, first.RoleID)
	edit.Key, edit.Version = "self", next.Version
	edit.Permissions = []string{"check_sources", "view_reference"}
	change(admin, edit, ErrDenied)
	exec(`DELETE FROM atlas_auth.user_roles WHERE user_id=1 AND role_id=$1`, first.RoleID)
	revoke := Change{Key: "revoke", Action: Revoke, RoleID: first.RoleID, Version: next.Version, UserID: 2}
	assignment := func() string {
		t.Helper()
		var id string
		if err := owner.QueryRow(ctx, "SELECT assignment_id::text FROM atlas_auth.user_roles WHERE user_id=2 AND role_id=$1", first.RoleID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	change(admin, revoke, ErrInvalid)
	revoke.AssignmentID = assignment()
	removed := change(admin, revoke, nil)
	assert(`SELECT count(*)=1 FROM audit.iam_events WHERE action='revoke_role' AND outcome='success'
		AND safe_changes->'before'->>'assignment_id'=$1`, revoke.AssignmentID)
	change(admin, grant, nil) // a replay after revocation must not restore access
	assert(`SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=2 AND role_id=$1)`, first.RoleID)
	// IAM-5-D04. A replacement grant can have the same role version.
	grant.Key, grant.Version = "reassign", next.Version
	change(admin, grant, nil)
	replacement := assignment()
	if replacement == revoke.AssignmentID || change(admin, revoke, nil) != removed {
		t.Fatal("replacement reused the ID or replay changed the original result")
	}
	current := revoke
	current.AssignmentID = replacement
	change(admin, current, ErrConflict) // same key, different grant
	revoke.Key = "stale-revoke"
	change(admin, revoke, ErrConflict)
	if assignment() != replacement {
		t.Fatal("stale revoke changed the replacement")
	}
	// IAM-5-I03. Two callers racing to remove the same instance share a receipt.
	current.Key = "current-revoke"
	type outcome struct {
		result Result
		err    error
	}
	start := make(chan struct{})
	replies := make(chan outcome, 2)
	for range 2 {
		go func() {
			<-start
			res, err := Apply(ctx, db, denials, admin, current)
			replies <- outcome{res, err}
		}()
	}
	close(start)
	a, b := <-replies, <-replies
	if a.err != nil || b.err != nil || a.result.OperationID == "" || a.result != b.result {
		t.Fatalf("concurrent revokes: %+v %+v", a, b)
	}
	assert(`SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=2 AND role_id=$1)
		AND (SELECT count(*) FROM audit.iam_events WHERE action='revoke_role' AND outcome='success'
			AND safe_changes->'before'->>'assignment_id'=$2)=1`, first.RoleID, replacement)

	// A direct writer cannot recycle a historical ID by supplying it explicitly.
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id,assignment_id) VALUES(2,$1,$2)", first.RoleID, replacement)
	inserted := assignment()
	exec("UPDATE atlas_auth.user_roles SET assignment_id=$1 WHERE user_id=2 AND role_id=$2", replacement, first.RoleID)
	updated := assignment()
	if inserted == replacement || updated == replacement || updated == inserted {
		t.Fatal("direct writer controlled the instance ID")
	}
	current.Key = "stale-direct"
	change(admin, current, ErrConflict)
	change(admin, Change{Key: "retire", Action: Retire, RoleID: first.RoleID, Version: next.Version}, nil)
	assert(`SELECT EXISTS(SELECT FROM atlas_auth.roles WHERE id=$1 AND retired_at IS NOT NULL)
		AND NOT EXISTS(SELECT FROM atlas_auth.effective_permissions WHERE user_id=2 AND permission='check_sources')`, first.RoleID)
	change(admin, Change{Key: "last", Action: Retire, RoleID: 3, Version: 1}, ErrDenied)
	assert(`SELECT atlas_auth.full_admin(1)`)

	// Out-of-band changes invalidate a previously reviewed role even if the
	// writer only touches its edges or omits a version in the UPDATE.
	direct := change(admin, Change{Key: "direct", Action: Create, Name: "direct", Permissions: []string{"view_reference"}}, nil)
	exec("INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES($1,'cancel_loads')", direct.RoleID)
	change(admin, Change{Key: "direct-grant", Action: Assign, UserID: 2, RoleID: direct.RoleID, Version: direct.Version}, ErrConflict)
	change(admin, Change{Key: "direct-edit", Action: Edit, Name: "stale", RoleID: direct.RoleID, Version: direct.Version}, ErrConflict)
	assert("SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE role_id=$1)", direct.RoleID)
	exec("UPDATE atlas_auth.roles SET name='renamed',version=1 WHERE id=$1", direct.RoleID)
	assert("SELECT version=$2::bigint+2 FROM atlas_auth.roles WHERE id=$1", direct.RoleID, direct.Version)

	// IAM-4-U01. A failed write must roll back its graph changes and leave a
	// separate sanitized audit even if the error is raised after the change.
	exec(`CREATE FUNCTION reject_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'canary-database'; END $$;
		CREATE TRIGGER fail_receipt BEFORE INSERT ON atlas_auth.policy_receipts
		FOR EACH ROW EXECUTE FUNCTION reject_receipt()`)
	create.Key = "failure"
	if _, err := Apply(ctx, db, denials, admin, create); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatalf("unredacted or missing failure: %v", err)
	}
	assert(`SELECT NOT EXISTS(SELECT FROM atlas_auth.roles WHERE name='different') AND
		(SELECT count(*)=1 FROM audit.iam_events WHERE outcome='failed' AND actor_id=1 AND action='create_role')`)
	assert(`SELECT NOT EXISTS(SELECT FROM audit.iam_events e WHERE e::text LIKE '%canary%')`)
	exec(`DROP TRIGGER fail_receipt ON atlas_auth.policy_receipts`)

	// IAM-4-R02. Wait for a known blocked writer before committing revocation.
	exec(`INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (4,3)`)
	countDenied := func(reason string) int {
		t.Helper()
		var count int
		if err := owner.QueryRow(ctx, "SELECT count(*) FROM audit.iam_events WHERE outcome='denied' AND actor_id=1 AND action='create_role' AND reason_code=$1", reason).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	blockWriter := func(revocation string, want error, reason string) {
		before := countDenied(reason)
		t.Helper()
		holder, err := owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Rollback(ctx) }()
		if _, err := holder.Exec(ctx, revocation); err != nil {
			t.Fatal(err)
		}
		blocked, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		done := make(chan error, 1)
		go func() { _, err := Apply(blocked, db, denials, admin, create); done <- err }()
		for {
			var waiting bool
			if err := holder.QueryRow(blocked, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND objid=28004 AND NOT granted)`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, want) {
			t.Fatalf("revoked writer: %v", err)
		}
		assert(`SELECT NOT EXISTS(SELECT FROM atlas_auth.roles WHERE name='different')`)
		if countDenied(reason) != before+1 {
			t.Fatal("missing independent audit for blocked writer")
		}
	}
	blockWriter("UPDATE atlas_auth.users SET authentication_cutoff=clock_timestamp() WHERE id=1", identity.ErrUnauthenticated, "invalid_session")
	admin.AuthenticatedAt = time.Now()
	blockWriter("DELETE FROM atlas_auth.user_roles WHERE user_id=1 AND role_id=3", ErrDenied, "policy_denied")
	// Even reading a successful receipt requires current delegation authority.
	change(admin, grant, ErrDenied)
	assert(`SELECT count(*)>=2 FROM audit.iam_events WHERE outcome='denied' AND actor_id=1 AND action='create_role' AND reason_code IS NOT NULL`)
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (1,3)")
	blockWriter("UPDATE atlas_auth.users SET status='inactive' WHERE id=1", identity.ErrUnauthenticated, "invalid_session")
	admin.AuthenticatedAt = time.Now()
	change(admin, grant, ErrDenied)
	exec("UPDATE atlas_auth.users SET status='active' WHERE id=1")
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (1,3)")
	admin.AuthenticatedAt = time.Now()
	// An alternate active link keeps the employee an administrator, but cannot
	// authorize a retired binding, even with fresh authentication.
	exec("INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES (1,'test','alternate')")
	blockWriter("UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE subject='user1'", identity.ErrUnauthenticated, "invalid_session")
	admin.AuthenticatedAt = time.Now()
	change(admin, grant, ErrDenied)
	admin.Subject = "alternate"
	change(admin, grant, nil)
	blockWriter("UPDATE atlas_auth.users SET authentication_cutoff='infinity' WHERE id=1", identity.ErrUnauthenticated, "invalid_session")
}

// IAM-5-D04. An employee, role and version do not identify a particular grant.
func TestRevokeRequiresAssignment(t *testing.T) {
	req := Change{Action: Revoke, Key: "revoke", RoleID: 3, Version: 1, UserID: 1}
	if req.valid() {
		t.Fatal("accepted a revoke without a reviewed assignment")
	}
	req.AssignmentID = "invalid"
	if req.valid() {
		t.Fatal("accepted malformed assignment ID")
	}
	req.AssignmentID = "a1b2c3d4-1234-4567-8abc-123456789abc"
	if !req.valid() {
		t.Fatal("rejected valid revoke")
	}
	req.Action = Assign
	if req.valid() {
		t.Fatal("assignment ID supplied for grant")
	}
}
