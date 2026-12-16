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
	reader  Catalog
	handler http.Handler
	viewer  string
}

func checkIdentityBoundary(t *testing.T, db *pgxpool.Pool, f catalogFixture, issuer string) {
	t.Helper()
	const other = "https://second.example.org"
	if _, err := db.Exec(t.Context(), "INSERT INTO atlas_auth.reference_roles (issuer, subject, role, granted_by) VALUES ($1, 'viewer', 'admin','fixture')", other); err != nil {
		t.Fatal(err)
	}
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
		handler := New("test", nil, CatalogAccess{Reader: f.reader, Authorizer: identity.NewAuthorizer(v, db)})
		return request(handler, "Bearer fixture-only", status)
	}
	v := testVerifier{subject: identity.Subject{Issuer: issuer, Subject: "viewer"}}
	if check(v, 200) != original {
		t.Fatal("catalog response changed with adapter")
	}
	check(testVerifier{err: identity.ErrUnavailable}, 503)
	v.subject.Issuer = other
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
