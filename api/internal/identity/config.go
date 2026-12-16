package identity

import (
	"errors"
	"os"
)

// ConfiguredVerifier keeps public routes usable without a sign-in provider.
// Only the Clerk adapter can be selected by deployment configuration.
func ConfiguredVerifier() (Verifier, error) {
	pem, path := os.Getenv("CLERK_JWT_KEY"), os.Getenv("CLERK_JWT_KEY_FILE")
	issuer, origin, audience := os.Getenv("CLERK_ISSUER"), os.Getenv("ATLAS_WEB_ORIGIN"), os.Getenv("ATLAS_API_AUDIENCE")
	switch {
	case path != "" && pem != "":
		return nil, errors.New("configure only one Clerk verification key source")
	case path != "":
		return NewClerkFromFile(issuer, origin, audience, path)
	case pem != "":
		return NewClerk(issuer, origin, audience, []byte(pem))
	default:
		return nil, nil
	}
}
