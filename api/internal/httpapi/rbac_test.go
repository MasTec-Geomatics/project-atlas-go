package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution/executiondb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor"
	"github.com/jackc/pgx/v5/pgxpool"
)

var protectedReference = []struct {
	method, path string
	permission   identity.Permission
}{
	{"GET", "/layers", "view_reference"},
	{"GET", "/sources", "view_reference"},
	{"GET", "/loads", "view_reference"},
	{"GET", "/sources/checks", "view_reference"},
	{"POST", "/loads", "submit_loads"},
	{"POST", "/loads/12/cancel", "cancel_loads"},
	{"POST", "/sources", "edit_sources"},
	{"PATCH", "/sources/301", "edit_sources"},
	{"POST", "/sources/check", "inspect_sources"},
	{"POST", "/sources/checks", "check_sources"},
	{"POST", "/sources/import", "import_sources"},
}

type checkPermission func(context.Context, string, identity.Permission) (identity.Subject, error)

func (check checkPermission) Check(ctx context.Context, header string, permission identity.Permission) (identity.Subject, error) {
	return check(ctx, header, permission)
}

func (check checkPermission) RecheckStream(ctx context.Context, actor identity.Subject, permission identity.Permission) error {
	current, err := check(ctx, "", permission)
	if err == nil && (current.EmployeeID != actor.EmployeeID || current.Subject != actor.Subject || current.Issuer != actor.Issuer) {
		return identity.ErrForbidden
	}
	return err
}

// Check every generated handler before it reaches the reference
// service, even when the policy error wraps internal diagnostic context.
func TestReferencePermissionBoundary(t *testing.T) {
	for _, route := range protectedReference {
		t.Run(route.method+route.path, func(t *testing.T) {
			for _, tc := range []struct {
				err  error
				code int
			}{
				{identity.ErrUnauthenticated, 401},
				{identity.ErrForbidden, 403},
				{identity.ErrUnavailable, 503},
			} {
				var checked identity.Permission
				auth := checkPermission(func(_ context.Context, header string, p identity.Permission) (identity.Subject, error) {
					checked = p
					return identity.Subject{}, fmt.Errorf("internal-canary %s: %w", header, tc.err)
				})
				h := New("test", nil, CatalogAccess{Authorizer: auth})
				req := httptest.NewRequest(route.method, "/api/v1/reference"+route.path, nil)
				req.Header.Set("Authorization", "Bearer credential-canary")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if checked != route.permission || w.Code != tc.code || strings.Contains(w.Body.String(), "canary") {
					t.Errorf("checked %s, want %s, got HTTP %d (%s), want %d without diagnostics", checked, route.permission, w.Code, w.Body, tc.code)
				}
			}
		})
	}
}

// Leave the reference service disconnected. A permitted
// request must reach its unavailable-service branch, and only that request.
func checkReferenceMatrix(t *testing.T, atlas *pgxpool.Pool, auth identity.Authorizer, token string) {
	t.Helper()
	h := New("test", nil, CatalogAccess{Authorizer: auth})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := atlas.Exec(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO atlas_auth.user_roles (user_id,role_id)
	 SELECT u.id,r.id FROM atlas_auth.users u, atlas_auth.roles r WHERE u.name='matrix' AND r.name='Single permission'`)
	for _, grant := range []identity.Permission{"", "view_reference", "submit_loads", "cancel_loads", "retry_loads", "edit_sources", "import_sources", "inspect_sources", "check_sources", "schedule_loads", "rollback_sources", "publish_reference", "manage_registry"} {
		exec(`DELETE FROM atlas_auth.role_permissions WHERE role_id=(SELECT id FROM atlas_auth.roles WHERE name='Single permission')`)
		if grant != "" {
			exec(`INSERT INTO atlas_auth.role_permissions (role_id,permission)
			 SELECT id,$1 FROM atlas_auth.roles WHERE name='Single permission'`, grant)
			actor, err := auth.Check(t.Context(), token, grant)
			if err != nil {
				t.Fatalf("grant %q missing: %v", grant, err)
			}
			if grant == identity.CheckSources || grant == identity.InspectSources {
				t.Run(string(grant), func(t *testing.T) {
					checkAdmittedStream(t, atlas, actor, grant)
				})
			}
		}
		for _, route := range protectedReference {
			req := httptest.NewRequest(route.method, "/api/v1/reference"+route.path, nil).WithContext(t.Context())
			req.Header.Set("Authorization", token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			want := http.StatusForbidden
			if grant == route.permission {
				want = http.StatusServiceUnavailable
			}
			if w.Code != want || (grant == route.permission && strings.Contains(w.Body.String(), "authorization")) {
				t.Fatalf("extra grant %q on %s %s: HTTP %d %s", grant, route.method, route.path, w.Code, w.Body)
			}
		}
	}
}

type revokeDuringValidation struct {
	LoadQueries
	revoke func()
}

func (q revokeDuringValidation) ActiveLoadScopes(ctx context.Context) ([]executiondb.ActiveLoadScopesRow, error) {
	rows, err := q.LoadQueries.ActiveLoadScopes(ctx)
	q.revoke()
	return rows, err
}

func revokeOperator(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	result, err := db.Exec(t.Context(), `DELETE FROM atlas_auth.user_roles WHERE user_id=(SELECT id FROM atlas_auth.users WHERE name='operator')`)
	if err != nil || result.RowsAffected() != 1 {
		t.Fatalf("revoke: %v", err)
	}
}

func checkQueuedLoad(t *testing.T, atlas, reference *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		var status string
		if err := reference.QueryRow(ctx, "SELECT status FROM atlas_etl.executions WHERE state='OK'").Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "succeeded" {
			break
		}
		if status != "queued" && status != "running" {
			t.Fatalf("load after revoke: %s", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertActor(t, atlas, reference, "operator", "SELECT requested_by FROM atlas_etl.executions WHERE state='OK'")
	restoreOperator(t, atlas)
}

func restoreOperator(t *testing.T, atlas *pgxpool.Pool) {
	t.Helper()
	if _, err := atlas.Exec(t.Context(), `INSERT INTO atlas_auth.user_roles (user_id,role_id)
	 SELECT u.id,r.id FROM atlas_auth.users u, atlas_auth.roles r WHERE u.name='operator' AND r.name='Operations'`); err != nil {
		t.Fatal(err)
	}
}

type onRead func([]byte) (int, error)

func (read onRead) Read(p []byte) (int, error) { return read(p) }

// The request body may block long after admission. Revoke between the first
// policy lookup and the reference write, then retry with a restored grant.
func checkWriteRevocation(t *testing.T, atlas *pgxpool.Pool, handler http.Handler, token, method, path, payload string) {
	t.Helper()
	body := strings.NewReader(payload)
	req := httptest.NewRequest(method, path, onRead(func(p []byte) (int, error) {
		if body.Len() == len(payload) {
			if _, err := atlas.Exec(t.Context(), "DELETE FROM atlas_auth.user_roles WHERE user_id=(SELECT id FROM atlas_auth.users WHERE name='maintainer')"); err != nil {
				t.Fatal(err)
			}
		}
		return body.Read(p)
	})).WithContext(t.Context())
	req.Header.Set("Authorization", token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if _, err := atlas.Exec(t.Context(), `INSERT INTO atlas_auth.user_roles (user_id,role_id)
	 SELECT u.id,r.id FROM atlas_auth.users u, atlas_auth.roles r WHERE u.name='maintainer' AND r.name='Maintainer'`); err != nil {
		t.Fatal(err)
	}
	if w.Code != 403 {
		t.Fatalf("revoked write: %d %s", w.Code, w.Body)
	}
}

type afterFirstEvent struct {
	*deadlineRecorder
	revoke func()
}

func (w *afterFirstEvent) Flush() {
	w.ResponseRecorder.Flush()
	if w.revoke != nil {
		w.revoke()
		w.revoke = nil
	}
}

// Commit revocation synchronously after the first flushed event,
// including when the remaining events were already fetched in the same poll.
func checkStreamRevocation(t *testing.T, db *pgxpool.Pool, checks *monitor.Checks, issuer, draft string) {
	t.Helper()
	for _, path := range []string{"/sources/check", "/sources/checks"} {
		for _, change := range []string{"role", "link", "cutoff", "lookup"} {
			t.Run(path+"/"+change, func(t *testing.T) {
				ctx := t.Context()
				name := t.Name()
				var id int64
				if err := db.QueryRow(ctx, `WITH u AS (
				 INSERT INTO atlas_auth.users(name,email,status) VALUES($1,'stream@example.org','active') RETURNING id
				), link AS (
				 INSERT INTO atlas_auth.external_identities (user_id,issuer,subject) SELECT id,$2,$1 FROM u
				) INSERT INTO atlas_auth.user_roles (user_id,role_id)
				    SELECT u.id,r.id FROM u,atlas_auth.roles r WHERE r.name='Maintainer' RETURNING user_id`, name, issuer).Scan(&id); err != nil {
					t.Fatal(err)
				}
				pool := readerPool(t, db)
				v := testVerifier{subject: identity.Subject{Issuer: issuer, Subject: name, AuthenticatedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Minute)}}
				h := New("test", nil, CatalogAccess{Checks: checks, Authorizer: identity.NewAuthorizer(v, pool)})
				w := &afterFirstEvent{deadlineRecorder: &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}}
				w.revoke = func() {
					var err error
					switch change {
					case "role":
						_, err = db.Exec(ctx, "DELETE FROM atlas_auth.user_roles WHERE user_id=$1", id)
					case "link":
						_, err = db.Exec(ctx, `WITH replacement AS (
						 INSERT INTO atlas_auth.external_identities (user_id,issuer,subject) VALUES ($1,$2,$3||'-replacement')
						) UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp()
						    WHERE user_id=$1 AND issuer=$2 AND subject=$3`, id, issuer, name)
					case "cutoff":
						_, err = db.Exec(ctx, "UPDATE atlas_auth.users SET authentication_cutoff=clock_timestamp() WHERE id=$1", id)
					case "lookup":
						pool.Close()
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				req := httptest.NewRequest(http.MethodPost, "/api/v1/reference"+path, strings.NewReader(draft)).WithContext(ctx)
				req.Header.Set("Authorization", "Bearer fixture-only")
				h.ServeHTTP(w, req)
				if w.Code != http.StatusOK || w.revoke != nil || strings.Count(w.Body.String(), "\n") != 1 || strings.Contains(w.Body.String(), `"stage":"failed"`) {
					t.Errorf("expected only the first progress event, got %d %s", w.Code, w.Body)
				}
			})
		}
	}
}

// If authorization changes after submission but before the first byte, the
// normal HTTP error contract still applies. A new actor cannot inherit a stream.
func TestStreamFirstEvent(t *testing.T) {
	actor := identity.Subject{EmployeeID: 11, Issuer: "issuer", Subject: "first"}
	for _, test := range []struct {
		err  error
		code int
	}{
		{identity.ErrUnauthenticated, 401},
		{identity.ErrForbidden, 403},
		{identity.ErrUnavailable, 503},
		{nil, 403},
	} {
		auth := checkPermission(func(context.Context, string, identity.Permission) (identity.Subject, error) {
			return identity.Subject{EmployeeID: 11, Issuer: "issuer", Subject: "replacement"}, test.err
		})
		s := server{catalog: CatalogAccess{Authorizer: auth}}
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		send := s.streamSender(w, req, actor, identity.CheckSources, time.Minute)
		if send("private-canary") || w.Code != test.code || w.Header().Get("Content-Type") != "application/json" || strings.Contains(w.Body.String(), "canary") {
			t.Errorf("expected %d without progress, got %d %s", test.code, w.Code, w.Body)
		}
	}
}

// Model time advancing past the admission credential without sleeping.
func checkAdmittedStream(t *testing.T, atlas *pgxpool.Pool, actor identity.Subject, permission identity.Permission) {
	t.Helper()
	expired := actor
	expired.ExpiresAt = time.Now().Add(-time.Second)
	auth := identity.NewAuthorizer(testVerifier{subject: expired}, atlas)
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(t.Context())
	req.Header.Set("Authorization", "Bearer fixture-only")
	if _, err := auth.Check(t.Context(), "Bearer fixture-only", permission); err != identity.ErrUnauthenticated {
		t.Fatalf("expired admission: %v", err)
	}
	wrong := actor
	wrong.EmployeeID++
	if err := auth.RecheckStream(t.Context(), wrong, permission); err != identity.ErrForbidden {
		t.Fatalf("different employee: %v", err)
	}
	s := server{catalog: CatalogAccess{Authorizer: auth}}
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	send := s.streamSender(w, req, expired, permission, time.Minute)
	if send("expired-canary") || w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "canary") {
		t.Errorf("expired %s stream returned %d %s", permission, w.Code, w.Body)
	}
	w = &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	send = s.streamSender(w, req, actor, permission, time.Minute)
	if !send("progress") || !send("more") {
		t.Fatalf("valid %s stream stopped: %s", permission, w.Body)
	}
	if _, err := atlas.Exec(t.Context(), "DELETE FROM atlas_auth.role_permissions WHERE role_id=(SELECT id FROM atlas_auth.roles WHERE name='Single permission')"); err != nil {
		t.Fatal(err)
	}
	if send("private-canary") || strings.Contains(w.Body.String(), "canary") {
		t.Fatal("continued after revocation")
	}
	if _, err := atlas.Exec(t.Context(), "INSERT INTO atlas_auth.role_permissions (role_id,permission) SELECT id,$1 FROM atlas_auth.roles WHERE name='Single permission'", permission); err != nil {
		t.Fatal(err)
	}
}
