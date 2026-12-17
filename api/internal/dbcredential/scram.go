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
	if err != nil || prepared != password || !norm.NFKC.IsNormalString(password) || strings.IndexFunc(password, mappedToNothing) >= 0 {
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

// SASLprep deletes these characters (RFC 3454, table B.1). PRECIS can
// preserve some of them, including contextually valid joiners.
func mappedToNothing(r rune) bool {
	switch r {
	case 0x00ad, 0x034f, 0x1806, 0x180b, 0x180c, 0x180d, 0x200b, 0x200c, 0x200d, 0x2060, 0xfeff:
		return true
	}
	return r >= 0xfe00 && r <= 0xfe0f
}
