package iamhandoff

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbcredential"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbaccess"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
)

func TestHandoff(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, IsCA: true, BasicConstraintsValid: true, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	write := func(name, kind string, b []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		path := t.TempDir() + "/" + name
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ATLAS_IAM_"+name, path)
	}
	b, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	write("CA", "CERTIFICATE", b, err)
	issue := func(host string) {
		p, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{host}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter}
		b, err := x509.CreateCertificate(rand.Reader, leaf, ca, p, key)
		write("CERT", "CERTIFICATE", b, err)
		b, err = x509.MarshalPKCS8PrivateKey(k)
		write("KEY", "PRIVATE KEY", b, err)
	}
	issue("iam-worker")
	cfg, err := ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	const canary = "employee-canary"
	req := dbaccess.Redemption{Version: 9007199254740993, Key: "key", Action: "rotate"}
	server := httptest.NewUnstartedServer(Handler(func(_ context.Context, h string, r dbaccess.Redemption, v string) (dbaccess.Status, error) {
		if h != "Bearer proof" || r != req || strings.Contains(v, canary) || !strings.HasPrefix(v, "SCRAM-SHA-256$32768:") {
			t.Error("unexpected credential envelope")
		}
		return dbaccess.Status{Version: r.Version + 1}, nil
	}))
	server.TLS = cfg
	server.StartTLS()
	defer server.Close()
	t.Setenv("ATLAS_IAM_ENDPOINT", server.URL)
	for _, name := range []string{"other", "api"} {
		issue(name)
		c, err := ConfiguredClient()
		if err != nil {
			t.Fatal(err)
		}
		result, err := c.Send(t.Context(), "Bearer proof", req, canary)
		if name == "other" && !errors.Is(err, identity.ErrUnavailable) {
			t.Fatal("accepted another client")
		}
		if name == "api" && (err != nil || result.Version != req.Version+1) {
			t.Fatal("failed verified handoff", err)
		}
	}
	t.Setenv("ATLAS_IAM_ENDPOINT", "http://iam-worker")
	if _, err := ConfiguredClient(); err == nil {
		t.Fatal("accepted plaintext")
	}
}

func TestRejectInsecureHandoff(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "https://iam-worker/credential", nil)
	r.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	Handler(nil).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}

func TestRejectUnstablePassword(t *testing.T) {
	for _, p := range []string{"", "  ", "A\u030a\u0221", "\uFF26oo", strings.Repeat("x", 1025)} {
		if _, ok := dbcredential.Verifier(p); ok {
			t.Fatal("accepted ambiguous or invalid password")
		}
	}
}

func TestSCRAMMappedCharacters(t *testing.T) {
	// Contextual joiners can pass PRECIS after a virama, but SASLprep
	// deletes them. A stable password in the same script remains valid.
	const prefix = "\u0915\u094d"
	const suffix = "\u0915"
	if _, ok := dbcredential.Verifier(prefix + suffix); !ok {
		t.Fatal("rejected stable password")
	}
	for _, r := range []rune{0x1806, 0x200c, 0x200d} {
		if _, ok := dbcredential.Verifier(prefix + string(r) + suffix); ok {
			t.Errorf("accepted mapped character %U", r)
		}
	}
}
