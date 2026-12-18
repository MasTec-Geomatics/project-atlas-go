package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Connect as actual logins. SET ROLE from a privileged session would not
// exercise the API's credential selection or the session user's memberships.
func runtimePools(t *testing.T, owner, reference *pgxpool.Pool, dsn string) database.Pools {
	t.Helper()
	ctx := t.Context()
	apiPassword, adminPassword := rand.Text(), rand.Text()
	if _, err := owner.Exec(ctx, `CREATE ROLE atlas_api LOGIN PASSWORD $1;
		CREATE ROLE atlas_admin LOGIN PASSWORD $2`, pgx.QueryExecModeSimpleProtocol, apiPassword, adminPassword); err != nil {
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
	pools, err := database.Open(ctx, address.String(), ref.String(), adminPassword)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pools.Close)
	if err := pools.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	return pools
}

func requirePrivilegeDenials(t *testing.T, pool *pgxpool.Pool, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		_, err := pool.Exec(t.Context(), statement)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatalf("expected insufficient privilege for %q, got %v", statement, err)
		}
	}
}

func TestAccessAdministration(t *testing.T) {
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
 INSERT INTO atlas_auth.users(name,email,status) VALUES ('admin','a@test.org','active'),('delegate','b@test.org','active');
 INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'fixture',name FROM atlas_auth.users;
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3);
 INSERT INTO atlas_auth.roles(name) VALUES ('Roles only');
 INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES(4,'manage_roles');
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(2,4);
 INSERT INTO atlas_auth.bootstrap(user_id) VALUES(1);
 INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;
 SELECT setval(pg_get_serial_sequence('atlas_auth.users','id'),9007199254740993,false);`)
	if err != nil {
		t.Fatal(err)
	}
	pools := runtimePools(t, db, nil, dsn)
	requirePrivilegeDenials(t, pools.Atlas,
		"UPDATE atlas_auth.users SET status='inactive' WHERE id=1",
		"INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(2,3)",
		"INSERT INTO audit.iam_events(actor_id,actor_kind,target_type,target_id,action,outcome) VALUES(1,'employee','role','3','assign_role','success')",
		"SELECT email FROM atlas_auth.users", "SET ROLE atlas_admin")
	requirePrivilegeDenials(t, pools.Admin, "DELETE FROM atlas_auth.users WHERE false", "SELECT * FROM audit.iam_events", "INSERT INTO atlas_auth.permissions(name) VALUES('forged')")
	auth := identity.NewAuthorizer(adminVerifier{time.Now()}, pools.Atlas)
	h := New("test", nil, CatalogAccess{Authorizer: auth, Admin: pools.Admin})
	const path = "/api/v1/admin/access"
	call := func(who, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s returned %d %s, want %d", who, body, w.Code, w.Body.String(), want)
		}
		return w.Body.String()
	}
	for _, body := range []string{"", `{"action":"create_role","name":"Bad","permissions":[]}`} {
		call("", body, 401)
		call("delegate", body, 403)
		call("unlinked", body, 403)
	}
	for _, old := range []string{"/api/v1/iam/employees", "/api/v1/iam/database", "/api/v1/iam/database/credential"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", old, nil))
		if w.Code != 404 {
			t.Fatal(old, w.Code)
		}
	}
	change := func(body string, code int) { t.Helper(); call("admin", body, code) }
	read := func() AccessAdmin {
		t.Helper()
		var data AccessAdmin
		if err := json.Unmarshal([]byte(call("admin", "", 200)), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	// Neither a partial administrator nor a caller who loses their role
	// between HTTP admission and the database transaction can read the directory.
	if _, err := db.Exec(ctx, "INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(2,3)"); err != nil {
		t.Fatal(err)
	}
	before, err := auth.Check(ctx, "Bearer delegate", "manage_roles")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "DELETE FROM atlas_auth.user_roles WHERE user_id=2 AND role_id=3"); err != nil {
		t.Fatal(err)
	}
	stale := New("test", nil, CatalogAccess{Admin: pools.Admin, Authorizer: checkPermission(func(context.Context, string, identity.Permission) (identity.Subject, error) { return before, nil })})
	for _, method := range []string{"GET", "POST"} {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"action":"create_role","name":"Bad","permissions":[]}`))
		w := httptest.NewRecorder()
		stale.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("stale administrator", method, w.Code)
		}
	}
	change(`{"action":"deactivate","user_id":"1","version":"1"}`, 403)
	change(`{"action":"assign","user_id":"1","role_id":"1","version":"1"}`, 403)
	change(`{"action":"activate","user_id":2,"version":"1"}`, 400)
	change(`{"action":"deactivate","user_id":"02","version":"1"}`, 400)
	change(`{"action":"deactivate","user_id":"2","version":"1","role_id":"3"}`, 400)
	change(`{"action":"revoke","user_id":"1","role_id":"3","version":"1"}`, 400)
	change(`{"action":"create_role","name":"Duplicate","permissions":["view_reference","view_reference"]}`, 400)
	change(`{"action":"edit_role","role_id":"3","version":"1","name":"Empty","permissions":[]}`, 400)
	change(`{"action":"create_role","name":"Bad","permissions":["unknown"]}`, 400)
	change(`{"action":"create_user","name":"New","email":"n@test.org","subject":"new","issuer":"other"}`, 400)
	const create = `{"action":"create_user","name":"New","email":"n@test.org","subject":"new"}`
	change(create, 204)
	change(create, 409)
	change(`{"action":"create_role","name":"Maps","permissions":["view_reference"]}`, 204)
	data := read()
	if len(data.Users) != 3 || len(data.Roles) != 5 || len(data.Permissions) == 0 {
		t.Fatal(data)
	}
	var role AccessRole
	for _, r := range data.Roles {
		if r.Name == "Maps" {
			role = r
		}
	}
	if role.Id == "" || role.Version != "1" {
		t.Fatal(role)
	}
	const id = "9007199254740993"
	user := func() AccessUser {
		t.Helper()
		for _, u := range read().Users {
			if u.Id == id {
				return u
			}
		}
		t.Fatal("missing user")
		return AccessUser{}
	}
	check := func(want error) {
		t.Helper()
		if _, err := auth.Check(ctx, "Bearer new", identity.ViewReference); !errors.Is(err, want) {
			t.Fatalf("permission %v, want %v", err, want)
		}
	}
	check(identity.ErrForbidden)
	assign := fmt.Sprintf(`{"action":"assign","user_id":"%s","role_id":"%s","version":"1"}`, id, role.Id)
	change(assign, 204)
	check(nil)
	revoke := fmt.Sprintf(`{"action":"revoke","user_id":"%s","role_id":"%s","version":"1","assignment_id":"%s"}`, id, role.Id, user().Assignments[0].AssignmentId)
	change(revoke, 204)
	check(identity.ErrForbidden)
	change(assign, 204)
	change(revoke, 409)
	check(nil)
	edit := fmt.Sprintf(`{"action":"edit_role","role_id":"%s","version":"1","name":"Maps","permissions":[]}`, role.Id)
	change(edit, 204)
	change(edit, 409)
	check(identity.ErrForbidden)
	change(assign, 409)
	change(fmt.Sprintf(`{"action":"deactivate","user_id":"%s","version":"1"}`, id), 204)
	if u := user(); u.Status != "inactive" || len(u.Assignments) != 0 {
		t.Fatal(u)
	}
	change(fmt.Sprintf(`{"action":"activate","user_id":"%s","version":"1"}`, id), 409)
	change(fmt.Sprintf(`{"action":"activate","user_id":"%s","version":"2"}`, id), 204)
	if u := user(); u.Status != "active" || len(u.Assignments) != 0 {
		t.Fatal(u)
	}
	check(identity.ErrUnauthenticated)
}

type adminVerifier struct{ at time.Time }

func (v adminVerifier) Verify(_ context.Context, token string) (identity.Subject, error) {
	return identity.Subject{Issuer: "fixture", Subject: token, AuthenticatedAt: v.at, ExpiresAt: v.at.Add(time.Hour)}, nil
}
