package clerkadmin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/clerk/clerk-sdk-go/v2"
)

func TestClerkEnrollment(t *testing.T) {
	const issuer = "https://issuer.example.org"
	const metadata = `{"atlas_enrollment":"enroll-1"}`
	const invitation = `{"id":"inv_123","status":"pending","email_address":"test@example.org","public_metadata":` + metadata + `,"url":"canary"}`
	sends, revoked := 0, 0
	pendingRevoked := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing backend authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /invitations":
			sends++
			var payload struct {
				Email    string            `json:"email_address"`
				Metadata map[string]string `json:"public_metadata"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Email != "test@example.org" || payload.Metadata["atlas_enrollment"] != "enroll-1" || len(payload.Metadata) != 1 {
				t.Error("unexpected invitation payload")
			}
			_, _ = fmt.Fprint(w, invitation)
		case "GET /invitations":
			_, _ = fmt.Fprintf(w, `{"data":[%s],"total_count":1}`, invitation)
		case "GET /users/user_match":
			_, _ = fmt.Fprintf(w, `{"id":"user_match","public_metadata":%s}`, metadata)
		case "GET /users/user_wrong":
			_, _ = fmt.Fprint(w, `{"id":"user_wrong","public_metadata":{"atlas_enrollment":"other"},"unsafe_metadata":`+metadata+`}`)
		case "GET /sessions":
			if r.URL.Query().Get("user_id") != "user_match" {
				t.Error("unscoped sessions")
			}
			if r.URL.Query().Get("status") == "pending" && !pendingRevoked {
				_, _ = fmt.Fprint(w, `{"data":[{"id":"sess_pending","user_id":"user_match","status":"pending"}],"total_count":1}`)
			} else if r.URL.Query().Get("status") == "active" && revoked == 0 {
				_, _ = fmt.Fprint(w, `{"data":[{"id":"sess_one","user_id":"user_match","status":"active"}],"total_count":1}`)
			} else {
				_, _ = fmt.Fprint(w, `{"data":[],"total_count":0}`)
			}
		case "POST /sessions/sess_pending/revoke":
			pendingRevoked = true
			_, _ = fmt.Fprint(w, `{"id":"sess_pending","user_id":"user_match","status":"revoked"}`)
		case "POST /sessions/sess_one/revoke":
			revoked++
			_, _ = fmt.Fprint(w, `{"id":"sess_one","user_id":"user_match","status":"revoked"}`)
		default:
			w.WriteHeader(503)
			_, _ = fmt.Fprint(w, `{"errors":[{"message":"canary"}]}`)
		}
	}))
	defer server.Close()
	p := newProvider(issuer, &clerk.ClientConfig{BackendConfig: clerk.BackendConfig{URL: &server.URL, Key: clerk.String("fixture"), HTTPClient: server.Client()}})
	ctx := t.Context()
	inv := lifecycle.Invitation{ID: "enroll-1", Issuer: issuer, Email: "test@example.org", ExpiresAt: time.Now().Add(time.Hour)}
	if New(issuer, "") != nil {
		t.Fatal("enabled without key")
	}
	if state, err := p.Invite(ctx, inv); err != nil || state != "sent" {
		t.Fatalf("send: %q %v", state, err)
	}
	if state, err := p.Lookup(ctx, inv); err != nil || state != "sent" || sends != 1 {
		t.Fatalf("lookup: %q %v", state, err)
	}
	inv.ID = "other"
	if state, _ := p.Lookup(ctx, inv); state != "ambiguous" {
		t.Fatalf("mismatched receipt: %s", state)
	}
	inv.Issuer = "other"
	if state, _ := p.Invite(ctx, inv); state != "unsupported" || sends != 1 {
		t.Fatal("foreign issuer")
	}
	for _, tc := range []struct {
		subject string
		ok      bool
	}{{"user_match", true}, {"user_wrong", false}, {"../users/user_match", false}} {
		if ok, err := p.VerifyInvitation(ctx, "enroll-1", issuer, tc.subject); ok != tc.ok || tc.ok && err != nil {
			t.Errorf("proof %q: %v %v", tc.subject, ok, err)
		}
	}
	if ok, err := p.VerifyInvitation(ctx, "enroll-1", issuer, "user_failure"); ok || err == nil || strings.Contains(err.Error(), "canary") {
		t.Error("unsafe provider error")
	}
	if err := p.Revoke(ctx, issuer, "user_match"); err != nil || revoked != 1 || !pendingRevoked {
		t.Fatalf("session: %v", err)
	}
	if err := p.Revoke(ctx, "other", "user_match"); err == nil {
		t.Error("foreign session")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if state, err := p.Lookup(canceled, lifecycle.Invitation{Issuer: issuer, ID: "enroll-1", Email: "test@example.org"}); state != "ambiguous" || err == nil {
		t.Error("canceled lookup")
	}
}

func TestRevokeRequiresSessionList(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusFound, `{"data":[],"total_count":0}`},
		{http.StatusNoContent, ""},
		{http.StatusOK, "{}"},
		{http.StatusOK, `{"data":null,"total_count":0}`},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = fmt.Fprint(w, tc.body)
		}))
		p := newProvider("issuer", &clerk.ClientConfig{BackendConfig: clerk.BackendConfig{URL: &server.URL, Key: clerk.String("fixture"), HTTPClient: server.Client()}})
		err := p.Revoke(t.Context(), "issuer", "user_match")
		server.Close()
		if err == nil {
			t.Errorf("confirmed revocation on %d %q", tc.status, tc.body)
		}
	}
}

func TestInvitationRejectsRedirectEvidence(t *testing.T) {
	const item = `{"id":"inv_123","status":"pending","public_metadata":{"atlas_enrollment":"id"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusFound)
		switch {
		case r.URL.Path == "/users/user_match":
			_, _ = fmt.Fprint(w, `{"id":"user_match","public_metadata":{"atlas_enrollment":"id"}}`)
		case r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `{"data":[`+item+`],"total_count":1}`)
		default:
			_, _ = fmt.Fprint(w, item)
		}
	}))
	defer server.Close()
	p := newProvider("issuer", &clerk.ClientConfig{BackendConfig: clerk.BackendConfig{URL: &server.URL, Key: clerk.String("fixture"), HTTPClient: server.Client()}})
	inv := lifecycle.Invitation{ID: "id", Issuer: "issuer", Email: "fixture@example.org"}
	for _, call := range []func(context.Context, lifecycle.Invitation) (string, error){p.Invite, p.Lookup} {
		if state, err := call(t.Context(), inv); err == nil || state != lifecycle.Ambiguous {
			t.Errorf("redirect returned %s, %v", state, err)
		}
	}
	if ok, err := p.VerifyInvitation(t.Context(), "id", "issuer", "user_match"); ok || err == nil {
		t.Errorf("redirect proved invitation: %v %v", ok, err)
	}
}

func TestRevokeInvitation(t *testing.T) {
	const item = `{"id":"inv_123","status":"pending","email_address":"before@example.org","public_metadata":{"atlas_enrollment":"old"}}`
	const revoked = `{"id":"inv_123","status":"revoked","revoked":true,"email_address":"before@example.org","public_metadata":{"atlas_enrollment":"old"}}`
	for _, tc := range []struct {
		name, data, response string
		total                int
		post, ok             bool
	}{
		{"pending", item, revoked, 1, true, true},
		{"already revoked", revoked, "", 1, false, true},
		{"optional revoked flag", strings.Replace(revoked, `"revoked":true,`, "", 1), "", 1, false, true},
		{"expired", strings.Replace(item, "pending", "expired", 1), "", 1, false, true},
		{"timeout", item, "", 1, true, false},
		{"wrong confirmation", item, strings.Replace(revoked, "inv_123", "inv_456", 1), 1, true, false},
		{"accepted", strings.Replace(item, "pending", "accepted", 1), "", 1, false, false},
		{"absent", "", "", 0, false, false},
		{"partial", item, "", 2, false, false},
		{"duplicate", item + "," + item, "", 2, false, false},
		{"duplicate revoked", revoked + "," + revoked, "", 2, false, false},
		{"wrong revoked recipient", strings.Replace(revoked, "before", "after", 1), "", 1, false, false},
		{"unrelated", strings.Replace(item, "old", "new", 1), "", 1, false, false},
		{"wrong recipient", strings.Replace(item, "before", "after", 1), "", 1, false, false},
		{"malformed id", strings.Replace(item, "inv_123", "../", 1), "", 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posted := false
			revokedRemotely := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /invitations":
					if r.URL.Query().Get("query") != "before@example.org" {
						t.Error("missing original recipient")
					}
					data, total := tc.data, tc.total
					if revokedRemotely {
						data, total = revoked, 1
					}
					status := r.URL.Query().Get("status")
					if status != "" && status != "revoked" {
						t.Errorf("unexpected filter %q", status)
					}
					if (status == "revoked") != strings.Contains(data, `"status":"revoked"`) {
						data, total = "", 0
					}
					_, _ = fmt.Fprintf(w, `{"data":[%s],"total_count":%d}`, data, total)
				case "POST /invitations/inv_123/revoke":
					if posted {
						t.Error("repeated revocation")
					}
					posted = true
					revokedRemotely = true
					if tc.response == "" {
						w.WriteHeader(http.StatusGatewayTimeout)
						_, _ = fmt.Fprint(w, `{"errors":[{"message":"canary"}]}`)
						return
					}
					_, _ = fmt.Fprint(w, tc.response)
				default:
					t.Error("unexpected request")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			p := newProvider("issuer", &clerk.ClientConfig{BackendConfig: clerk.BackendConfig{URL: &server.URL, Key: clerk.String("fixture"), HTTPClient: server.Client()}})
			inv := lifecycle.Invitation{ID: "old", Issuer: "issuer", Email: "before@example.org"}
			err := p.RevokeInvitation(t.Context(), inv)
			if (err == nil) != tc.ok || posted != tc.post || (err != nil && err != errUnavailable) {
				t.Fatalf("posted %v, error %v", posted, err)
			}
			if tc.name == "timeout" && p.RevokeInvitation(t.Context(), inv) != nil {
				t.Fatal("could not reconcile lost revocation response")
			}
		})
	}
}
