package clerkadmin

import (
	"context"
	"regexp"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/clerk/clerk-sdk-go/v2/invitation"
)

var invitationID = regexp.MustCompile(`^inv_[a-zA-Z0-9]+$`)

// RevokeInvitation always reads provider state first, including after a
// timeout. An email match alone never authorizes invalidation.
func (p *provider) RevokeInvitation(ctx context.Context, inv lifecycle.Invitation) error {
	if inv.Issuer != p.issuer || inv.Email == "" || inv.ID == "" {
		return errUnavailable
	}
	list, err := p.invites.List(ctx, &invitation.ListParams{Query: &inv.Email, ListParams: clerk.ListParams{Limit: clerk.Int64(100)}})
	if err != nil || list == nil || !successful(list.Response) || list.TotalCount != int64(len(list.Invitations)) {
		return errUnavailable
	}
	var target *clerk.Invitation
	for _, item := range list.Invitations {
		if item == nil || !matches(item.PublicMetadata, inv.ID) {
			continue
		}
		if target != nil || !invitationID.MatchString(item.ID) || !strings.EqualFold(item.EmailAddress, inv.Email) {
			return errUnavailable
		}
		target = item
	}
	if target == nil {
		return errUnavailable
	}
	if target.Status == "revoked" || target.Status == "expired" {
		return nil
	}
	if target.Status != "pending" || target.Revoked {
		return errUnavailable
	}
	result, err := p.invites.Revoke(ctx, target.ID)
	if err != nil || result == nil || !successful(result.Response) || result.ID != target.ID || result.Status != "revoked" {
		return errUnavailable
	}
	return nil
}
