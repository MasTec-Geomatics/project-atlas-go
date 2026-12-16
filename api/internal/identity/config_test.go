package identity

import (
	"errors"
	"testing"
)

func TestConfiguredVerifier(t *testing.T) {
	for _, key := range []string{"CLERK_JWT_KEY", "CLERK_JWT_KEY_FILE", "CLERK_ISSUER", "ATLAS_API_AUDIENCE", "ATLAS_WEB_ORIGIN"} {
		t.Setenv(key, "")
	}
	if v, err := ConfiguredVerifier(); v != nil || err != nil {
		t.Fatalf("unconfigured: %v %v", v, err)
	}
	if _, err := NewAuthorizer(nil, nil).Check(t.Context(), "Bearer example", ViewReference); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	t.Setenv("CLERK_JWT_KEY_FILE", t.TempDir()+"/missing.pem")
	t.Setenv("CLERK_ISSUER", "https://fixture.clerk.accounts.dev")
	t.Setenv("ATLAS_WEB_ORIGIN", "https://example.org")
	if _, err := ConfiguredVerifier(); err == nil {
		t.Fatal("accepted empty audience")
	}
	t.Setenv("ATLAS_API_AUDIENCE", "atlas-api")
	v, err := ConfiguredVerifier()
	if err != nil || v == nil {
		t.Fatalf("file configuration: %v", err)
	}
	t.Setenv("CLERK_JWT_KEY", "not a key")
	if _, err := ConfiguredVerifier(); err == nil {
		t.Fatal("accepted conflicting sources")
	}
}
