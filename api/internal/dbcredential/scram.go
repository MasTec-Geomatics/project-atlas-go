package dbcredential

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/secure/precis"
	"golang.org/x/text/unicode/norm"
)

// Verifier prepares an employee password for the protected PostgreSQL handoff.
func Verifier(password string) (string, bool) {
	if utf8.RuneCountInString(password) > 1024 || strings.TrimSpace(password) == "" {
		return "", false
	}
	// Require stable preparation across pgx and libpq (SASLprep NFKC).
	// Some clients fall back to raw bytes for newer Unicode characters.
	prepared, err := precis.OpaqueString.String(password)
	if err != nil || prepared != password || !norm.NFKC.IsNormalString(password) {
		return "", false
	}
	var salt [16]byte
	rand.Read(salt[:])
	key, err := pbkdf2.Key(sha256.New, prepared, salt[:], 32768, 32)
	if err != nil {
		return "", false
	}
	derive := func(label string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(label))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(derive("Client Key"))
	enc := base64.StdEncoding.EncodeToString
	return "SCRAM-SHA-256$32768:" + enc(salt[:]) + "$" + enc(stored[:]) + ":" + enc(derive("Server Key")), true
}
