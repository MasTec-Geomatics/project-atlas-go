package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedEmployees(t *testing.T, db *pgxpool.Pool, issuer string) {
	t.Helper()
	_, err := db.Exec(t.Context(), `
WITH employees AS (
 INSERT INTO atlas_auth.users (name,email,status)
 SELECT subject, 'same@example.org', CASE WHEN subject = 'inactive' THEN 'inactive' ELSE 'active' END
 FROM atlas_auth.reference_roles WHERE subject <> 'unlinked'
 RETURNING id, name
)
INSERT INTO atlas_auth.external_identities(user_id,issuer,subject,retired_at)
SELECT id,$1,name, CASE WHEN name='retired' THEN now() END FROM employees`, issuer)
	if err != nil {
		t.Fatal(err)
	}
	// Legacy viewer and operator rows are inert. Give these fixtures separate,
	// reviewed grants so compatibility cases exercise the same reference data.
	const other = "https://second.example.org"
	if _, err := db.Exec(t.Context(), "INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by) VALUES ($1, 'viewer', 'admin','fixture')", other); err != nil {
		t.Fatal(err)
	}

	_, err = db.Exec(t.Context(), `
INSERT INTO atlas_auth.users (name,email,status) VALUES
 ('admin','admin@example.org','active'), ('matrix','matrix@example.org','active');
INSERT INTO atlas_auth.external_identities (user_id, issuer, subject)
 SELECT id,(SELECT issuer FROM atlas_auth.external_identities WHERE subject='maintainer'),name
 FROM atlas_auth.users WHERE name IN ('matrix','admin');
INSERT INTO atlas_auth.roles (name) VALUES ('Catalog'), ('Operations'), ('Single permission');
INSERT INTO atlas_auth.role_permissions (role_id,permission)
 SELECT id,'view_reference' FROM atlas_auth.roles WHERE name='Catalog';
INSERT INTO atlas_auth.role_permissions (role_id,permission)
 SELECT id,unnest(ARRAY['submit_loads','cancel_loads','check_sources']) FROM atlas_auth.roles WHERE name='Operations';
INSERT INTO atlas_auth.user_roles (user_id,role_id)
 SELECT u.id,r.id FROM atlas_auth.users u JOIN atlas_auth.roles r ON r.name=CASE u.name
 WHEN 'admin' THEN 'Admin' WHEN 'maintainer' THEN 'Maintainer' WHEN 'matrix' THEN 'Standard user'
 WHEN 'operator' THEN 'Operations' ELSE 'Catalog' END WHERE u.status='active';
INSERT INTO atlas_auth.bootstrap (user_id) SELECT id FROM atlas_auth.users WHERE name='admin';
INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;
CREATE ROLE reader_fixture;
GRANT USAGE ON SCHEMA atlas_auth, audit TO reader_fixture;
GRANT SELECT ON atlas_auth.users, atlas_auth.external_identities,
    atlas_auth.policy_activation, atlas_auth.effective_permissions TO reader_fixture;
GRANT EXECUTE ON FUNCTION audit.deny_permission(bigint,text,text) TO reader_fixture;`)
	if err != nil {
		t.Fatal(err)
	}
}

func readerPool(t *testing.T, db *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := db.Config()
	cfg.ConnConfig.RuntimeParams["role"] = "reader_fixture"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func assertActor(t *testing.T, db, ref *pgxpool.Pool, name, query string) {
	t.Helper()
	var id int64
	var actual string
	if err := db.QueryRow(t.Context(), "SELECT id FROM atlas_auth.users WHERE name=$1", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := ref.QueryRow(t.Context(), query).Scan(&actual); err != nil || actual != fmt.Sprintf("employee:%d", id) {
		t.Fatalf("reference actor %q, want employee %d: %v", actual, id, err)
	}
}

// This adapter exists only in test binaries. Exercise the same router and live policy lookup.
type testVerifier struct {
	subject identity.Subject
	err     error
}

func (v testVerifier) Verify(_ context.Context, credential string) (identity.Subject, error) {
	if credential != "fixture-only" {
		return identity.Subject{}, identity.ErrUnauthenticated
	}
	return v.subject, v.err
}

type catalogFixture struct {
	policy  *pgxpool.Pool
	reader  Catalog
	handler http.Handler
	viewer  string
}

func checkIdentityBoundary(t *testing.T, db *pgxpool.Pool, f catalogFixture, issuer string) {
	t.Helper()
	request := func(h http.Handler, token string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/reference/layers", nil).WithContext(t.Context())
		r.Header.Set("Authorization", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("want %d, got %d: %s", want, w.Code, w.Body)
		}
		return w.Body.String()
	}
	request(f.handler, "Bearer fixture-only", 401)
	original := request(f.handler, f.viewer, 200)
	check := func(v testVerifier, status int) string {
		t.Helper()
		handler := New("test", nil, CatalogAccess{Reader: f.reader, Authorizer: identity.NewAuthorizer(v, f.policy)})
		return request(handler, "Bearer fixture-only", status)
	}
	v := testVerifier{subject: identity.Subject{Issuer: issuer, Subject: "viewer", ExpiresAt: time.Now().Add(time.Minute)}}
	if check(v, 200) != original {
		t.Fatal("catalog response changed with adapter")
	}
	check(testVerifier{err: identity.ErrUnavailable}, 503)
	v.subject.Issuer = "https://second.example.org"
	check(v, 403)
	v.subject.Issuer = issuer
	v.subject.Subject = "cutoff"
	cutoff := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if _, err := db.Exec(t.Context(), "UPDATE atlas_auth.users SET authentication_cutoff=$1 WHERE name='cutoff'", cutoff); err != nil {
		t.Fatal(err)
	}
	check(v, 401)
	v.subject.AuthenticatedAt = cutoff.Add(-time.Second)
	check(v, 401)
	v.subject.AuthenticatedAt = cutoff.Add(time.Second)
	check(v, 200)
}
