package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// The client and the session adapter are both test-only.
type iamFixture struct{ start time.Time }

func (f iamFixture) Verify(_ context.Context, token string) (identity.Subject, error) {
	if !strings.HasPrefix(token, "canary-") {
		return identity.Subject{}, identity.ErrUnauthenticated
	}
	return identity.Subject{Issuer: "fixture", Subject: strings.TrimPrefix(token, "canary-"), AuthenticatedAt: f.start, ExpiresAt: f.start.Add(10 * time.Minute)}, nil
}

func (iamFixture) Invite(_ context.Context, inv lifecycle.Invitation) (string, error) {
	if inv.Subject != "new" || inv.Issuer != "fixture" || inv.ID == "" {
		return "", errors.New("canary")
	}
	return "sent", nil
}

func (iamFixture) Lookup(context.Context, lifecycle.Invitation) (string, error) {
	return "", errors.New("canary")
}
func (iamFixture) Revoke(context.Context, string, string) error { return errors.New("canary") }

func asIAM(subject string) RequestEditorFn {
	return func(_ context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer canary-"+subject)
		return nil
	}
}

// Connect as actual logins. SET ROLE from a privileged session would not
// exercise the API's credential selection or the session user's memberships.
func iamRuntimePools(t *testing.T, owner, reference *pgxpool.Pool, dsn string) database.Pools {
	t.Helper()
	ctx := t.Context()
	apiPassword, iamPassword := rand.Text(), rand.Text()
	t.Setenv("ATLAS_IAM_AUTHORITY_PASSWORD", rand.Text())
	if _, err := owner.Exec(ctx, `CREATE ROLE atlas_api LOGIN PASSWORD $1;
		CREATE ROLE atlas_iam LOGIN PASSWORD $2;CREATE ROLE atlas_iam_authority LOGIN PASSWORD $3`, pgx.QueryExecModeSimpleProtocol, apiPassword, iamPassword, os.Getenv("ATLAS_IAM_AUTHORITY_PASSWORD")); err != nil {
		t.Fatal("create isolated logins")
	}
	grants, err := os.ReadFile("../../../deploy/local/atlas-grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, string(grants)); err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid container address")
	}
	address.User = url.UserPassword("atlas_api", apiPassword)
	// The Atlas-only fixture reuses its disposable database for the reference ping.
	ref := *address
	if reference != nil {
		ref.Path = "/reference"
		grants, err := os.ReadFile("../../../deploy/local/reference-api-grants.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reference.Exec(ctx, string(grants)); err != nil {
			t.Fatal(err)
		}
	}
	pools, err := database.Open(ctx, address.String(), ref.String(), "atlas_iam", iamPassword)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pools.Close)
	if err := pools.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	return pools
}

func requireIAMPrivilegeDenials(t *testing.T, pool *pgxpool.Pool, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		_, err := pool.Exec(t.Context(), statement)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatalf("expected insufficient privilege for %q, got %v", statement, err)
		}
	}
}

// IAM-5-L01..03, D04. Use the generated client and real router through
// enrollment, privilege changes, independent approval and deactivation.
func TestIAMAdministration(t *testing.T) {
	ctx := t.Context()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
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
	_, err = db.Exec(ctx, `
 INSERT INTO atlas_auth.users(name,email,status) SELECT name,'test@example.org','active' FROM unnest(ARRAY['admin','second','third','basic','delegate','database']) name;
 INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'fixture',name FROM atlas_auth.users;
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3),(2,3),(3,3),(4,1);
 INSERT INTO atlas_auth.roles(name) VALUES ('delegate'),('database');
 INSERT INTO atlas_auth.role_permissions(role_id,permission)
 SELECT id, CASE name WHEN 'delegate' THEN 'manage_roles' ELSE 'manage_database' END FROM atlas_auth.roles WHERE name IN ('delegate','database');
 INSERT INTO atlas_auth.user_roles(user_id,role_id) SELECT u.id,r.id FROM atlas_auth.users u JOIN atlas_auth.roles r USING(name);
 INSERT INTO atlas_auth.bootstrap(user_id) VALUES(1);
 INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;
 SELECT setval(pg_get_serial_sequence('atlas_auth.users','id'),9007199254740993,false);
 SELECT setval(pg_get_serial_sequence('atlas_auth.roles','id'),9007199254740993,false);
 SELECT setval(pg_get_serial_sequence('audit.iam_events','id'),9007199254740993,false);`)
	if err != nil {
		t.Fatal(err)
	}
	pools := iamRuntimePools(t, db, nil, dsn)
	// Older grants survive GRANT-only setup. Reject them before API startup.
	grants, err := os.ReadFile("../../../deploy/local/atlas-grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{
		"GRANT SELECT(outcome) ON audit.iam_events TO atlas_api",
		"GRANT UPDATE(state) ON atlas_auth.external_effects TO atlas_iam",
		"GRANT ALTER SYSTEM ON PARAMETER session_replication_role TO atlas_iam",
		"GRANT SET ON PARAMETER session_replication_role TO atlas_iam_authority",
	} {
		t.Run(extra, func(t *testing.T) {
			tx, err := db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err = tx.Exec(ctx, extra); err != nil {
				t.Fatal(err)
			}
			_, err = tx.Exec(ctx, string(grants))
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "42501" {
				t.Fatalf("expected grant setup to reject excess privileges, got %v", err)
			}
		})
	}
	requireIAMPrivilegeDenials(t, pools.Atlas,
		"INSERT INTO atlas_auth.users(name,email) VALUES('unauthorized','fixture@example.org')",
		"UPDATE atlas_auth.users SET status='inactive' WHERE id=4",
		"UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE user_id=4",
		"INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES(4,'fixture','alternate')",
		"INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(4,3)",
		"UPDATE atlas_auth.user_roles SET role_id=3 WHERE false",
		"DELETE FROM atlas_auth.user_roles WHERE false",
		"INSERT INTO audit.iam_events(actor_id,actor_kind,target_type,target_id,action,outcome) VALUES(1,'employee','role','3','assign_role','success')",
		"SELECT email FROM atlas_auth.users",
		"SELECT id FROM audit.iam_events",
		"SET ROLE atlas_iam",
	)
	requireIAMPrivilegeDenials(t, pools.IAM,
		"SELECT audit.deny_policy(1,'fixture','admin',1,1,'assign_role','policy_denied')",
		"UPDATE atlas_auth.external_effects SET state='confirmed' WHERE kind='database_suspension'",
		"SELECT safe_changes FROM audit.iam_events",
		"UPDATE audit.iam_events SET outcome='success' WHERE false",
		"DELETE FROM audit.iam_events WHERE false",
		"INSERT INTO atlas_auth.bootstrap(user_id) VALUES(4)",
	)
	if _, err := pools.Atlas.Exec(ctx, "SELECT audit.deny_policy(1,'fixture','admin',42,3,'success','success')"); err != nil {
		t.Fatal(err)
	}
	var constrained bool
	if err := db.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(outcome='denied' AND action='policy_change' AND reason_code='policy_denied')
		FROM audit.iam_events WHERE target_type='role' AND target_id='42'`).Scan(&constrained); err != nil || !constrained {
		t.Fatal("ordinary denial routine accepted supplied audit content", err)
	}
	f := iamFixture{time.Now()}
	auth := identity.NewAuthorizer(f, pools.Atlas)
	server := httptest.NewServer(New("test", nil, CatalogAccess{Authorizer: auth, IAM: &IAMAccess{DB: pools.IAM, Denials: pools.Atlas, Verifier: f, Provider: f}}))
	defer server.Close()
	client, err := NewClientWithResponses(server.URL, WithRequestEditorFn(asIAM("admin")))
	if err != nil {
		t.Fatal(err)
	}
	control, err := os.ReadFile("../../../deploy/local/iam-control.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "CREATE ROLE atlas_iam_worker;CREATE ROLE atlas_iam_worker_authority;"+string(control)); err != nil {
		t.Fatal(err)
	}
	requireIAMPrivilegeDenials(t, pools.Atlas, "SELECT * FROM atlas_auth.database_operations", "SET ROLE atlas_iam_worker")
	change, err := client.IAMChangeDatabaseWithResponse(ctx, &IAMChangeDatabaseParams{IdempotencyKey: "database-create"}, IAMDatabaseChange{Action: "create", UserId: "4", Group: "reference_reader"})
	if err != nil || change.JSON200 == nil || change.JSON200.State != "pending" || change.JSON200.Version != "1" {
		t.Fatalf("database creation failed: %v %+v", err, change)
	}
	self, err := client.IAMGetOwnDatabaseWithResponse(ctx, asIAM("basic"))
	if err != nil || self.JSON200 == nil || self.JSON200.UserId != "4" || self.JSON200.OperationId != change.JSON200.OperationId {
		t.Fatal("missing personal status", err)
	}
	other, err := client.IAMGetDatabaseWithResponse(ctx, "4", asIAM("basic"))
	if err != nil || other.StatusCode() != 403 {
		t.Fatal("administrative status leaked", err)
	}
	password := "canary"
	insecure, err := client.IAMDatabaseCredentialWithResponse(ctx, &IAMDatabaseCredentialParams{IdempotencyKey: "setup"}, IAMCredentialChange{Action: "setup", Password: &password, Version: "1", OperationId: self.JSON200.OperationId}, asIAM("basic"), func(_ context.Context, r *http.Request) error { r.Header.Set("X-Forwarded-Proto", "https"); return nil })
	if err != nil || insecure.StatusCode() != 400 || strings.Contains(string(insecure.Body), password) {
		t.Fatal("insecure setup", err)
	}
	employee := func(key string, cmd IAMEmployeeChange, code int, edit ...RequestEditorFn) IAMEmployeeResult {
		t.Helper()
		r, err := client.IAMChangeEmployeeWithResponse(ctx, &IAMChangeEmployeeParams{IdempotencyKey: key}, cmd, edit...)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode() != code || strings.Contains(string(r.Body), "canary") {
			t.Fatalf("employee %s: %d %s", key, r.StatusCode(), r.Body)
		}
		if code != 200 {
			return IAMEmployeeResult{}
		}
		if r.JSON200 == nil || r.JSON200.OperationId == "" {
			t.Fatal("missing employee receipt")
		}
		return *r.JSON200
	}
	role := func(key string, cmd IAMRoleChange, code int, edit ...RequestEditorFn) IAMRoleResult {
		t.Helper()
		r, err := client.IAMChangeRoleWithResponse(ctx, &IAMChangeRoleParams{IdempotencyKey: key}, cmd, edit...)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode() != code || strings.Contains(string(r.Body), "canary") {
			t.Fatalf("role %s: %d %s", key, r.StatusCode(), r.Body)
		}
		if code != 200 {
			return IAMRoleResult{}
		}
		if r.JSON200 == nil || r.JSON200.OperationId == "" {
			t.Fatal("missing role receipt")
		}
		return *r.JSON200
	}
	prove := func(enrollment, subject string, code int) {
		t.Helper()
		r, err := client.IAMProveEnrollmentWithResponse(ctx, &IAMProveEnrollmentParams{IdempotencyKey: "proof-" + subject}, IAMEnrollmentProof{EnrollmentId: enrollment}, asIAM(subject))
		if err != nil || r.StatusCode() != code || strings.Contains(string(r.Body), "canary") {
			t.Fatalf("proof %s: %+v %v", subject, r, err)
		}
	}
	employee("missing-email", IAMEmployeeChange{Action: CreateEmployee, Name: "Incomplete"}, 400)
	role("missing-instance", IAMRoleChange{Action: RevokeRole, UserId: "4", RoleId: "1", Version: "1"}, 400)
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM audit.iam_events WHERE actor_id=1 AND reason_code='invalid_request' AND outcome='denied'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("invalid command audit count %d: %v", count, err)
	}
	const malformed = "a1b2c3d4_1234_4567_8abc_123456789abc"
	prove(malformed, "new", 400)
	employee("bad-confirm", IAMEmployeeChange{Action: Confirm, UserId: "3", Version: "1", EnrollmentId: malformed}, 400)
	create := IAMEmployeeChange{Action: CreateEmployee, Name: "Employee", Email: "new@example.org"}
	employee("not-admin", create, 403, asIAM("basic"))
	pending := employee("create", create, 200)
	if pending.UserId != "9007199254740993" || pending.State != "pending" || employee("create", create, 200) != pending {
		t.Fatal("non-idempotent create")
	}
	create.Name = "Different"
	employee("create", create, 409)
	id := pending.UserId
	inv := employee("invite", IAMEmployeeChange{Action: Invite, UserId: id, Version: pending.Version, Issuer: "fixture", Subject: "new"}, 200)
	if inv.State != "sent" || inv.EnrollmentId == "" {
		t.Fatalf("invitation: %+v", inv)
	}
	prove(inv.EnrollmentId, "basic", 403)
	prove(inv.EnrollmentId, "new", 200)
	check := func(want error) {
		t.Helper()
		if _, err := auth.Check(ctx, "Bearer canary-new", identity.ViewReference); !errors.Is(err, want) {
			t.Fatalf("reference permission: %v, want %v", err, want)
		}
	}
	check(identity.ErrForbidden)
	active := employee("confirm", IAMEmployeeChange{Action: Confirm, UserId: id, Version: inv.Version, EnrollmentId: inv.EnrollmentId}, 200)
	if active.State != "active" {
		t.Fatal("failed activation")
	}
	check(identity.ErrForbidden)
	custom := role("create", IAMRoleChange{Action: CreateRole, Name: "Limited", Permissions: []string{"view_profile"}}, 200)
	edit := IAMRoleChange{Action: EditRole, Name: "Limited", RoleId: custom.RoleId, Version: custom.Version, Permissions: []string{"view_reference"}}
	edited := role("edit", edit, 200)
	role("stale", edit, 409)
	grant := IAMRoleChange{Action: AssignRole, RoleId: custom.RoleId, Version: edited.Version, UserId: id}
	role("grant", grant, 403, asIAM("delegate"))
	role("self-assign", IAMRoleChange{Action: AssignRole, RoleId: "1", Version: "1", UserId: "5"}, 403, asIAM("delegate"))
	// A failed approval connection must not erase a denied policy decision.
	savedAuthority := os.Getenv("ATLAS_IAM_AUTHORITY_PASSWORD")
	t.Setenv("ATLAS_IAM_AUTHORITY_PASSWORD", "")
	role("outage", IAMRoleChange{Action: AssignRole, RoleId: custom.RoleId, Version: edited.Version, UserId: "1"}, 403)
	t.Setenv("ATLAS_IAM_AUTHORITY_PASSWORD", savedAuthority)
	var policyDenied bool
	if err := db.QueryRow(ctx, `SELECT count(*)=1 FROM audit.iam_events WHERE actor_id=1
	    AND target_type='role' AND target_id=$1 AND action='assign_role' AND outcome='denied' AND reason_code='policy_denied'`, custom.RoleId).Scan(&policyDenied); err != nil || !policyDenied {
		t.Fatal("missing policy denial during approval outage", err)
	}
	role("db-edit", edit, 403, asIAM("database"))
	employee("db-link", IAMEmployeeChange{Action: Link, UserId: id, Version: active.Version, Issuer: "fixture", Subject: "other"}, 403, asIAM("database"))
	var denials int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM audit.iam_events WHERE outcome='denied' AND actor_id IN (5,6)").Scan(&denials); err != nil || denials != 4 {
		t.Fatalf("delegation denials %d: %v", denials, err)
	}
	role("grant", grant, 200)
	role("seed", IAMRoleChange{Action: AssignRole, RoleId: "1", Version: "1", UserId: id}, 200)
	check(nil)
	instance := func() string {
		t.Helper()
		r, err := client.IAMGetAccessWithResponse(ctx, id)
		if err != nil || r.JSON200 == nil || len(r.JSON200.Assignments) != 2 || !slices.Contains(r.JSON200.Permissions, "view_reference") || !slices.Contains(r.JSON200.Permissions, "view_profile") {
			t.Fatalf("access: %+v %v", r, err)
		}
		for _, a := range r.JSON200.Assignments {
			if a.RoleId == custom.RoleId && a.AssignmentId != "" && slices.Contains(a.Permissions, "view_reference") {
				return a.AssignmentId
			}
		}
		t.Fatal("missing assignment instance")
		return ""
	}
	revoke := grant
	revoke.Action, revoke.AssignmentId = RevokeRole, instance()
	role("revoke", revoke, 200)
	check(identity.ErrForbidden)
	role("regrant", grant, 200)
	role("stale-revoke", revoke, 409)
	check(nil)
	revoke.AssignmentId = instance()
	role("current-revoke", revoke, 200)
	check(identity.ErrForbidden)
	link := employee("link", IAMEmployeeChange{Action: Link, UserId: "3", Version: "1", Issuer: "fixture", Subject: "other"}, 200)
	prove(link.EnrollmentId, "other", 200)
	confirm := IAMEmployeeChange{Action: Confirm, UserId: "3", Version: link.Version, EnrollmentId: link.EnrollmentId}
	employee("self", confirm, 403)
	employee("independent", confirm, 200, asIAM("second"))
	disabled := employee("disable", IAMEmployeeChange{Action: Deactivate, UserId: id, Version: active.Version}, 200)
	if disabled.State != "inactive" {
		t.Fatal("employee not deactivated")
	}
	check(identity.ErrUnauthenticated)
	list, err := client.IAMListEmployeesWithResponse(ctx, nil)
	if err != nil || list.JSON200 == nil || !slices.ContainsFunc(*list.JSON200, func(e IAMEmployee) bool {
		return e.Id == id && e.DatabaseSuspension == "not_applicable" && slices.Equal(e.PendingEffects, []string{"provider_revocation"})
	}) {
		t.Fatalf("pending effects: %+v %v", list, err)
	}
	audit, err := client.IAMListAuditWithResponse(ctx, nil)
	if err != nil || audit.JSON200 == nil || len(*audit.JSON200) == 0 || strings.Contains(string(audit.Body), "canary") || strings.Contains(string(audit.Body), "@example.org") {
		t.Fatal("audit response missing or unsafe")
	}
	before := (*audit.JSON200)[0].Id
	page, err := client.IAMListAuditWithResponse(ctx, &IAMListAuditParams{Before: &before})
	if err != nil || page.JSON200 == nil || len(*audit.JSON200) < 2 || len(*page.JSON200) == 0 || (*page.JSON200)[0].Id != (*audit.JSON200)[1].Id {
		t.Fatalf("audit cursor %s skipped or repeated a record: %v", before, err)
	}
	denied, err := client.IAMListAuditWithResponse(ctx, nil, asIAM("basic"))
	if err != nil || denied.StatusCode() != 403 {
		t.Fatal("audit permission not enforced")
	}
}
