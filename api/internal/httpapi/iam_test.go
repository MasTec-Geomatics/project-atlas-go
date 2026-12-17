package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamread"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/policy"
)

// Authentication failures must take precedence over request parsing errors.
// A parameter rejected by the generated wrapper must never echo user input.
func TestIAMAuthorizationBoundary(t *testing.T) {
	for _, route := range []struct {
		method, path string
		permission   identity.Permission
	}{
		{"GET", "employees", "manage_employees"},
		{"GET", "employees/1/database", "manage_database"},
		{"GET", "database/self", "use_application"},
		{"POST", "database", "manage_database"},
		{"POST", "database/credential", "use_application"},
		{"GET", "employees/1/access", "manage_employees"},
		{"GET", "employees/1/enrollments", "manage_identities"},
		{"GET", "employees/1/links", "manage_identities"},
		{"GET", "permissions", "manage_roles"},
		{"GET", "roles", "manage_roles"},
		{"GET", "audit", "review_audit"},
		{"POST", "roles", "manage_roles"},
		{"POST", "employees", "manage_employees"},
		{"GET", "employees/canary/access", "manage_employees"},
		{"GET", "audit?before=canary", "review_audit"},
	} {
		t.Run(route.method+"/"+route.path, func(t *testing.T) {
			for _, test := range []struct {
				cause  error
				status int
			}{
				{identity.ErrUnauthenticated, 401},
				{identity.ErrForbidden, 403},
				{identity.ErrUnavailable, 503},
			} {
				var checked identity.Permission
				auth := checkPermission(func(_ context.Context, header string, permission identity.Permission) (identity.Subject, error) {
					checked = permission
					return identity.Subject{}, fmt.Errorf("canary %s: %w", header, test.cause)
				})
				h := New("test", nil, CatalogAccess{Authorizer: auth})
				req := httptest.NewRequest(route.method, "/api/v1/iam/"+route.path, strings.NewReader("canary"))
				req.Header.Set("Authorization", "Bearer canary")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if checked != route.permission || w.Code != test.status || strings.Contains(w.Body.String(), "canary") || w.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("want %s and %d, got %q and %d: %s", route.permission, test.status, checked, w.Code, w.Body)
				}
			}
		})
	}
}

func TestIAMInvalidCommands(t *testing.T) {
	auth := checkPermission(func(context.Context, string, identity.Permission) (identity.Subject, error) {
		return identity.Subject{EmployeeID: 1}, nil
	})
	h := New("test", nil, CatalogAccess{Authorizer: auth})
	for _, input := range []string{
		`{"action":"create_employee","authorization":"canary"}`,
		`{"action":"create_employee","action":"invite"}`,
		`{"Action":"create_employee"}`,
		`{"action":"create_employee"}{}`,
		`{"action":"prove","enrollment_id":"canary"}`,
		`null`,
		`{"action":"deactivate","user_id":9007199254740993,"version":1}`,
		`{"action":"deactivate","user_id":"9223372036854775808","version":"1"}`,
		`{"action":"deactivate","user_id":"1","version":"01"}`,
		`{"action":"create_employee","name":"` + strings.Repeat("x", 128<<10) + `"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/iam/employees", strings.NewReader(input))
		req.Header.Set("Idempotency-Key", "key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 400 || strings.Contains(w.Body.String(), "canary") {
			t.Fatalf("invalid input: %d %s", w.Code, w.Body)
		}
	}
}

func TestIAMParametersAndIdempotency(t *testing.T) {
	auth := checkPermission(func(_ context.Context, header string, _ identity.Permission) (identity.Subject, error) {
		if header != "Bearer fixture-only" {
			return identity.Subject{}, identity.ErrUnauthenticated
		}
		return identity.Subject{EmployeeID: 1}, nil
	})
	h := New("test", nil, CatalogAccess{Authorizer: auth})
	for _, tc := range []struct {
		method, path string
		keys         []string
		status       int
	}{
		{"GET", "employees?after=-1", nil, 400},
		{"GET", "employees?after=%zz", nil, 400},
		{"GET", "roles?after=%zz", nil, 400},
		{"GET", "audit?before=%zz", nil, 400},
		{"GET", "audit?before=0", nil, 400},
		{"GET", "audit?before=", nil, 400},
		{"GET", "audit?before=01", nil, 400},
		{"GET", "audit?before=9223372036854775808", nil, 400},
		{"GET", "audit?before=9223372036854775807", nil, 503},
		{"GET", "audit", nil, 503},
		{"GET", "audit?before=3", nil, 503},
		{"GET", "employees/canary/links", nil, 400},
		{"GET", "audit?before=canary", nil, 400},
		{"GET", "employees/0/access", nil, 400},
		{"GET", "roles", nil, 503},
		{"POST", "roles", nil, 400},
		{"POST", "roles", []string{"key", "canary"}, 400},
		{"POST", "roles", []string{" "}, 400},
		{"POST", "roles", []string{strings.Repeat("a", 129)}, 400},
		{"POST", "roles", []string{strings.Repeat("é", 64)}, 503},
		{"POST", "roles", []string{strings.Repeat("é", 65)}, 400},
		{"POST", "roles", []string{"key"}, 503},
	} {
		req := httptest.NewRequest(tc.method, "/api/v1/iam/"+tc.path, strings.NewReader(`{"action":"create_role","name":"example","permissions":[]}`))
		req.Header.Set("Authorization", "Bearer fixture-only")
		for _, key := range tc.keys {
			req.Header.Add("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "canary") {
			t.Errorf("%s %s: want %d got %d %s", tc.method, tc.path, tc.status, w.Code, w.Body)
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/iam/audit", nil)
	req.Header.Add("Authorization", "Bearer fixture-only")
	req.Header.Add("Authorization", "Bearer canary")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("ambiguous credential returned %d", w.Code)
	}
}

func TestIAMEnrollmentCredential(t *testing.T) {
	iam := IAMAccess{Verifier: testVerifier{subject: identity.Subject{Issuer: "fixture", Subject: "pending"}}}
	for _, header := range []string{"", "Basic fixture-only", "Bearer", "Bearer canary", "Bearer fixture-only extra", "Bearer fixture-only"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/iam/enrollments/prove", nil)
		req.Header.Set("Authorization", header)
		subject, err := iam.proof(req)
		if header == "Bearer fixture-only" {
			if err != nil || subject.Subject != "pending" || subject.EmployeeID != 0 {
				t.Fatal("expected provider identity only")
			}
		} else if err != identity.ErrUnauthenticated {
			t.Fatal("accepted invalid proof credential")
		}
	}
}

func TestIAMPolicyResponseAfterAdmission(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{identity.ErrUnauthenticated, http.StatusUnauthorized},
		{policy.ErrDenied, http.StatusForbidden},
		{policy.ErrInvalid, http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		iamResponse(w, nil, tc.err)
		if w.Code != tc.status {
			t.Errorf("%v returned %d, want %d", tc.err, w.Code, tc.status)
		}
	}
}

func TestIAMExactReadIDs(t *testing.T) {
	w := httptest.NewRecorder()
	iamResponse(w, []iamread.Event{{ID: 9007199254740993, ActorID: 9223372036854775807}}, nil)
	for _, pair := range []string{`"id":"9007199254740993"`, `"actor_id":"9223372036854775807"`} {
		if !strings.Contains(w.Body.String(), pair) {
			t.Errorf("missing %s in %s", pair, w.Body)
		}
	}
}
