// Package clerkadmin handles the optional Clerk management credential.
// The session verifier never receives the backend key.
package clerkadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/clerk/clerk-sdk-go/v2/invitation"
	"github.com/clerk/clerk-sdk-go/v2/session"
	"github.com/clerk/clerk-sdk-go/v2/user"
)

type provider struct {
	issuer   string
	invites  *invitation.Client
	users    *user.Client
	sessions *session.Client
}

var (
	errUnavailable = errors.New("provider management unavailable")
	userID         = regexp.MustCompile(`^user_[a-zA-Z0-9]+$`)
	sessionID      = regexp.MustCompile(`^sess_[a-zA-Z0-9]+$`)
)

// New returns nil when management is not configured. The domain reports
// unsupported invitations and keeps unconfirmed revocations pending.
func New(issuer, key string) lifecycle.Provider {
	if issuer == "" || key == "" {
		return nil
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errUnavailable }}
	return newProvider(issuer, &clerk.ClientConfig{BackendConfig: clerk.BackendConfig{Key: &key, HTTPClient: client}})
}

func newProvider(issuer string, config *clerk.ClientConfig) *provider {
	return &provider{issuer: issuer, invites: invitation.NewClient(config), users: user.NewClient(config), sessions: session.NewClient(config)}
}

// Clerk copies backend-controlled public metadata to the newly enrolled
// account. The correlation ID is not a credential or evidence on its own.
type binding struct {
	Enrollment string `json:"atlas_enrollment"`
}

func matches(data json.RawMessage, id string) bool {
	var b binding
	return id != "" && json.Unmarshal(data, &b) == nil && b.Enrollment == id
}

// The SDK treats redirects as successful, even without a Location header.
func successful(response *clerk.APIResponse) bool {
	return response != nil && response.StatusCode >= 200 && response.StatusCode < 300
}

func (p *provider) Invite(ctx context.Context, inv lifecycle.Invitation) (string, error) {
	// Clerk invitations create a new subject. Existing accounts use link.
	if inv.Issuer != p.issuer || inv.Subject != "" {
		return lifecycle.Unsupported, nil
	}
	data, err := json.Marshal(binding{inv.ID})
	if err != nil {
		return lifecycle.Ambiguous, errUnavailable
	}
	metadata := json.RawMessage(data)
	result, err := p.invites.Create(ctx, &invitation.CreateParams{EmailAddress: inv.Email, PublicMetadata: &metadata, ExpiresInDays: clerk.Int64(1)})
	if err != nil || result == nil || !successful(result.Response) || !sent(result, inv) {
		return lifecycle.Ambiguous, errUnavailable
	}
	return lifecycle.Sent, nil
}

func sent(i *clerk.Invitation, inv lifecycle.Invitation) bool {
	return i != nil && i.ID != "" && !i.Revoked && (i.Status == "pending" || i.Status == "accepted") && matches(i.PublicMetadata, inv.ID)
}

func (p *provider) Lookup(ctx context.Context, inv lifecycle.Invitation) (string, error) {
	if inv.Issuer != p.issuer || inv.Subject != "" {
		return lifecycle.Unsupported, nil
	}
	// Missing or partial results never authorize a resend.
	list, err := p.invites.List(ctx, &invitation.ListParams{Query: &inv.Email, ListParams: clerk.ListParams{Limit: clerk.Int64(100)}})
	if err != nil || list == nil || !successful(list.Response) {
		return lifecycle.Ambiguous, errUnavailable
	}
	for _, item := range list.Invitations {
		if sent(item, inv) {
			return lifecycle.Sent, nil
		}
	}
	return lifecycle.Ambiguous, nil
}

func (p *provider) VerifyInvitation(ctx context.Context, id, issuer, subject string) (bool, error) {
	if issuer != p.issuer || !userID.MatchString(subject) {
		return false, nil
	}
	account, err := p.users.Get(ctx, subject)
	if err != nil || account == nil || !successful(account.Response) {
		return false, errUnavailable
	}
	return account.ID == subject && matches(account.PublicMetadata, id), nil
}

func (p *provider) Revoke(ctx context.Context, issuer, subject string) error {
	if issuer != p.issuer || !userID.MatchString(subject) {
		return errUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Pending sessions may become active while we revoke them.
	for _, status := range []string{"pending", "active"} {
		if err := p.revokeSessions(ctx, subject, status); err != nil {
			return err
		}
	}
	return nil
}

func (p *provider) revokeSessions(ctx context.Context, subject, status string) error {
	// The set shrinks on each revoke. Only an empty final read confirms it.
	for {
		list, err := p.sessions.List(ctx, &session.ListParams{UserID: &subject, Status: &status})
		// The SDK accepts redirects and empty bodies as successful responses.
		if err != nil || list == nil || list.Response == nil || list.Response.StatusCode != http.StatusOK || list.Sessions == nil {
			return errUnavailable
		}
		if len(list.Sessions) == 0 {
			if list.TotalCount != 0 {
				return errUnavailable
			}
			return nil
		}
		for _, s := range list.Sessions {
			if s == nil || s.UserID != subject || !sessionID.MatchString(s.ID) {
				return errUnavailable
			}
			result, err := p.sessions.Revoke(ctx, &session.RevokeParams{ID: s.ID})
			if err != nil || result == nil || !successful(result.Response) || result.ID != s.ID || result.Status != "revoked" {
				return errUnavailable
			}
		}
	}
}
