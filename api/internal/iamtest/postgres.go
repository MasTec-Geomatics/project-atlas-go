// Package iamtest supplies an isolated TLS PostgreSQL fixture for IAM tests.
package iamtest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Start(t *testing.T, ctx context.Context, database string) (*postgres.PostgresContainer, *pgxpool.Config) {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		path := filepath.Join(dir, name)
		check(t, os.WriteFile(path, b, 0o600))
		return path
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)
	der, err := x509.MarshalECPrivateKey(key)
	check(t, err)
	keyPath := write("test.key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err = x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	check(t, err)
	certPath := write("test.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	conf := write("postgresql.conf", []byte(`listen_addresses='*'
ssl=on
ssl_cert_file='/tmp/testcontainers-go/postgres/server.cert'
ssl_key_file='/tmp/testcontainers-go/postgres/server.key'
log_statement='all'
autovacuum_naptime='1s'
`))
	hba := write("hostssl.sh", []byte(`printf 'local all all trust\nhostssl all all all scram-sha-256\n' > "$PGDATA/pg_hba.conf"`))
	c, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase(database), postgres.WithConfigFile(conf), postgres.WithSSLCert(certPath, certPath, keyPath), postgres.WithInitScripts(hba), postgres.BasicWaitStrategies())
	if c != nil {
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			check(t, c.Terminate(cleanup))
		})
	}
	check(t, err)
	dsn, err := c.ConnectionString(ctx, "sslmode=verify-full", "sslrootcert="+certPath)
	check(t, err)
	cfg, err := pgxpool.ParseConfig(dsn)
	check(t, err)
	return c, cfg
}
