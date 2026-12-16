package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
)

func TestInput(t *testing.T) {
	const valid = `{"request":{"action":"link","issuer":"https://test.example","subject":"subject","approver_id":12,"approval":"CHANGE-1"},"token":"proof","approver_token":"independent"}`
	got, err := readInput(strings.NewReader(valid))
	if err != nil || got.Request.Subject != "subject" || got.Request.ApproverID != 12 || got.Token != "proof" || got.ApproverToken != "independent" {
		t.Fatal("lost mapping or proof")
	}
	for _, bad := range []string{"", "null", valid + "{}", `{"request":{"approver":{"subject":"secret"}}}`, `{"unknown":"secret"}`, valid + strings.Repeat(" ", 65536)} {
		if _, err := readInput(strings.NewReader(bad)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("invalid input accepted or leaked")
		}
	}
}

type fixture struct{ at time.Time }

func (f fixture) Verify(_ context.Context, token string) (identity.Subject, error) {
	if token != "valid" {
		return identity.Subject{}, errors.New("provider error")
	}
	return identity.Subject{Subject: "verified", AuthenticatedAt: f.at, ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func TestProof(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		at    time.Time
		token string
		want  bool
	}{
		{now, "valid", true},
		{now.Add(-time.Minute), "valid", true},
		{time.Time{}, "valid", false},
		{now, "bad", false},
		{now.Add(-6 * time.Minute), "valid", false},
		{now.Add(time.Minute), "valid", false},
	} {
		got := proof(t.Context(), fixture{tc.at}, tc.token, now)
		if (got.Subject == "verified") != tc.want {
			t.Errorf("unexpected proof for %v", tc)
		}
	}
}
