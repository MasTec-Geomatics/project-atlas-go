package dbtarget

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbcredential"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget/dbtargetdb"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func startTarget(t *testing.T, ctx context.Context) (*postgres.PostgresContainer, *pgxpool.Config) {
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
	c, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("reference"), postgres.WithConfigFile(conf), postgres.WithSSLCert(certPath, certPath, keyPath), postgres.WithInitScripts(hba), postgres.BasicWaitStrategies())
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

func verifier(t *testing.T, password string) string {
	t.Helper()
	value, ok := dbcredential.Verifier(password)
	if !ok {
		t.Fatal("could not prepare credential")
	}
	return value
}

func TestDatabaseTarget(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	container, cfg := startTarget(t, ctx)
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	defer admin.Close()
	sql := func(q string) { t.Helper(); _, err := admin.Exec(ctx, q); check(t, err) }
	sql("CREATE DATABASE atlas")
	sql(`REVOKE ALL ON DATABASE atlas,reference FROM PUBLIC;
 CREATE ROLE reference_reader;
 CREATE ROLE reference_maintainer;
 GRANT reference_reader TO reference_maintainer;
 CREATE ROLE atlas_iam_executor LOGIN PASSWORD 'fixture';
 CREATE ROLE loader;
 CREATE ROLE api;
 CREATE ROLE etl;
 GRANT CONNECT ON DATABASE reference TO reference_reader,reference_maintainer,atlas_iam_executor;
 CREATE SCHEMA layers AUTHORIZATION loader;
 CREATE SCHEMA atlas_etl;
 SET ROLE loader;
 CREATE TABLE layers.source AS SELECT 1 id, 'private' metadata;
 CREATE VIEW layers.published AS SELECT id FROM layers.source;
 CREATE TABLE layers.layer_styles(id int);
 GRANT USAGE ON SCHEMA layers TO reference_reader;
 GRANT SELECT ON layers.published, layers.layer_styles TO reference_reader;
 ALTER DEFAULT PRIVILEGES IN SCHEMA layers GRANT SELECT ON TABLES TO reference_reader;
 RESET ROLE;`)
	script, err := os.ReadFile("../../../deploy/local/iam-target.sql")
	check(t, err)
	sql(string(script))
	sql(string(script))
	config := cfg.Copy()
	config.ConnConfig.User = "atlas_iam_executor"
	config.ConnConfig.Password = "fixture"
	executor, err := pgxpool.NewWithConfig(ctx, config)
	check(t, err)
	defer executor.Close()
	check(t, executor.Ping(ctx))
	deny := func(role, statement string) {
		t.Helper()
		tx, err := admin.Begin(ctx)
		check(t, err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, "SET LOCAL SESSION AUTHORIZATION "+pgx.Identifier{role}.Sanitize())
		check(t, err)
		if _, err = tx.Exec(ctx, statement); err == nil {
			t.Fatalf("%s could %s", role, statement)
		}
	}
	for _, role := range []string{"api", "etl", "atlas_iam_executor"} {
		for _, statement := range []string{"CREATE ROLE forbidden", "GRANT reference_reader TO api", "SET ROLE atlas_role_owner", "SET ROLE atlas_signal_owner", "SELECT * FROM layers.source", "UPDATE atlas_iam.accounts SET generation=0", "UPDATE atlas_iam.receipts SET drain_wait='{}'"} {
			deny(role, statement)
		}
		if role != "atlas_iam_executor" {
			deny(role, "SET ROLE atlas_iam_executor")
			deny(role, "SELECT atlas_iam.inspect(1)")
		}
	}
	deny("atlas_signal_owner", "CREATE ROLE forbidden")
	const reader = "reference_reader"
	const maintainer = "reference_maintainer"
	request := func(id, g int64, a, group string) Request {
		return Request{EmployeeID: id, Generation: g, OperationID: fmt.Sprintf("11111111-1111-1111-%04d-%012d", id, g), Action: a, Group: group}
	}
	apply := func(r Request) Observation {
		t.Helper()
		v, err := Apply(ctx, executor, r)
		check(t, err)
		if r.Action != "inspect" && v.Generation != r.Generation {
			t.Fatalf("generation %+v", v)
		}
		return v
	}
	reject := func(r Request) {
		t.Helper()
		if _, err := Apply(ctx, executor, r); err == nil {
			t.Fatalf("accepted %s", r.Action)
		}
	}
	for _, group := range []string{"postgres", "reference_reader;", "r'", "å", strings.Repeat("a", 80)} {
		reject(request(1, 1, "create", group))
	}
	sql("CREATE ROLE atlas_qgis_2")
	reject(request(2, 1, "create", reader))
	if v := apply(request(3, 1, "disable", "")); !v.Terminated || v.Login != "" {
		t.Fatal(v)
	}
	reject(request(3, 1, "create", reader))
	reject(request(3, 2, "create", reader))
	if v := apply(request(3, 2, "reenable", "")); v.Login != "atlas_qgis_3" || v.Enabled || v.Group != "" {
		t.Fatal(v)
	}
	apply(request(3, 3, "assign", reader))
	if v := apply(request(3, 4, "assign", "")); v.Enabled || !v.Terminated || v.Group != "" {
		t.Fatal(v)
	}
	create := request(1, 1, "create", reader)
	for range 2 {
		if v := apply(create); v.Enabled || v.Login != "atlas_qgis_1" || v.Group != reader || v.Drift {
			t.Fatal(v)
		}
	}
	deny("atlas_iam_executor", "ALTER ROLE atlas_qgis_1 LOGIN")
	sql("SET ROLE loader; CREATE TABLE layers.future(id int); RESET ROLE")
	canary := "canary-" + rand.Text()
	setup := request(1, 2, "setup", reader)
	setup.Verifier = canary
	reject(setup)
	setup.Verifier = verifier(t, canary)
	malformed := setup
	malformed.OperationID = "invalid-operation"
	reject(malformed)
	if !apply(setup).Enabled {
		t.Fatal("setup")
	}
	reject(setup)
	login := cfg.ConnConfig.Copy()
	login.User = "atlas_qgis_1"
	login.Password = canary
	refused := func(c *pgx.ConnConfig) {
		t.Helper()
		if conn, err := pgx.ConnectConfig(ctx, c); err == nil {
			_ = conn.Close(ctx)
			t.Fatal("accepted invalid credentials or TLS")
		}
	}
	bad := login.Copy()
	bad.TLSConfig = login.TLSConfig.Clone()
	bad.TLSConfig.ServerName = "invalid.example"
	refused(bad)
	bad = login.Copy()
	bad.TLSConfig = login.TLSConfig.Clone()
	bad.TLSConfig.RootCAs = x509.NewCertPool()
	refused(bad)
	user, err := pgx.ConnectConfig(ctx, login)
	check(t, err)
	defer func() { _ = user.Close(ctx) }()
	_, err = user.Exec(ctx, "SELECT * FROM layers.published, layers.layer_styles, layers.future")
	check(t, err)
	if _, err = user.Exec(ctx, "SELECT * FROM layers.source"); err == nil {
		t.Fatal("source visible")
	}
	for _, r := range []string{"atlas_iam_executor", "atlas_role_owner", "etl", "api"} {
		deny(r, fmt.Sprintf("SELECT pg_terminate_backend(%d)", user.PgConn().PID()))
	}
	rotate := request(1, 3, "rotate", reader)
	rotate.Verifier = verifier(t, rand.Text())
	apply(rotate)
	refused(login)
	upgrade := request(1, 4, "assign", maintainer)
	if v := apply(upgrade); !v.Enabled || v.Group != maintainer || len(v.Inherited) != 1 || v.Inherited[0] != reader {
		t.Fatal(v)
	}
	reject(create)
	if v := apply(request(1, 5, "assign", reader)); v.Enabled || !v.Terminated || v.Group != reader {
		t.Fatal(v)
	}
	if err = user.Ping(ctx); err == nil {
		t.Fatal("session survived downgrade")
	}
	reject(setup)
	sql("GRANT etl TO atlas_qgis_1")
	reject(request(1, 6, "reenable", reader))
	if v := apply(request(1, 6, "remove", "")); !v.Terminated || !v.Drift {
		t.Fatal(v)
	}
	sql("REVOKE etl FROM atlas_qgis_1")
	apply(request(1, 7, "reenable", reader))
	for _, entry := range [][2]string{
		{"GRANT SELECT ON layers.source TO atlas_qgis_1", "REVOKE SELECT ON layers.source FROM atlas_qgis_1"},
		{"CREATE SCHEMA own AUTHORIZATION atlas_qgis_1", "DROP SCHEMA own"},
		{"GRANT CONNECT ON DATABASE atlas TO PUBLIC", "REVOKE CONNECT ON DATABASE atlas FROM PUBLIC"},
		{"ALTER ROLE atlas_qgis_1 CREATEDB", "ALTER ROLE atlas_qgis_1 NOCREATEDB"},
		{"GRANT INSERT ON atlas_iam.accounts TO etl", "REVOKE INSERT ON atlas_iam.accounts FROM etl"},
		{"GRANT CREATE ON SCHEMA atlas_iam TO api", "REVOKE CREATE ON SCHEMA atlas_iam FROM api"},
		{"ALTER FUNCTION atlas_iam.drain(bigint,uuid) SET search_path=public", "ALTER FUNCTION atlas_iam.drain(bigint,uuid) SET search_path=pg_catalog,pg_temp"},
		{"GRANT EXECUTE ON FUNCTION atlas_iam.inspect(bigint) TO PUBLIC", "REVOKE EXECUTE ON FUNCTION atlas_iam.inspect(bigint) FROM PUBLIC"},
	} {
		sql(entry[0])
		reject(request(1, 8, "assign", maintainer))
		sql(entry[1])
	}
	apply(request(1, 8, "assign", maintainer))
	sql("DROP ROLE atlas_qgis_1;CREATE ROLE atlas_qgis_1 LOGIN")
	reject(request(1, 9, "disable", ""))
	var enabled bool
	check(t, admin.QueryRow(ctx, "SELECT rolcanlogin FROM pg_roles WHERE rolname='atlas_qgis_1'").Scan(&enabled))
	if !enabled {
		t.Fatal("replacement touched")
	}
	// A competing operation waits on the account lock until the first
	// catalog mutation and its receipt commit together.
	tx, err := executor.Begin(ctx)
	check(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	create4 := request(4, 1, "create", reader)
	state, err := dbtargetdb.New(tx).ApplyChange(ctx, dbtargetdb.ApplyChangeParams{
		Employee: 4, Operation: create4.OperationID, Generation: 1, Action: "create", TargetGroup: reader,
	})
	check(t, err)
	if state != "applied" {
		t.Fatal(state)
	}
	blocked, cancelWait := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancelWait()
	if _, err = Apply(blocked, executor, request(4, 2, "assign", maintainer)); err == nil || blocked.Err() == nil {
		t.Fatal("assignment raced create")
	}
	check(t, tx.Commit(ctx))
	apply(request(4, 2, "assign", maintainer))
	credential := request(4, 3, "setup", maintainer)
	credential.Verifier = setup.Verifier
	apply(credential)
	login.User = "atlas_qgis_4"
	qgis, err := pgx.ConnectConfig(ctx, login)
	check(t, err)
	defer func() { _ = qgis.Close(ctx) }()
	// Stop between commit of NOLOGIN and signaling. A redelivery must
	// complete the exact pending drain and leave only one receipt.
	reset := request(4, 4, "reset", maintainer)
	state, err = dbtargetdb.New(executor).ApplyChange(ctx, dbtargetdb.ApplyChangeParams{
		Employee: 4, Operation: reset.OperationID, Generation: 4, Action: "reset", TargetGroup: maintainer,
	})
	check(t, err)
	if state != "drain" {
		t.Fatal(state)
	}
	refused(login)
	// Never use a historical authorization snapshot to signal live sessions.
	for _, isolation := range []pgx.TxIsoLevel{pgx.RepeatableRead, pgx.Serializable} {
		old, err := executor.BeginTx(ctx, pgx.TxOptions{IsoLevel: isolation})
		check(t, err)
		drained, err := dbtargetdb.New(old).Drain(ctx, dbtargetdb.DrainParams{Employee: 4, Operation: reset.OperationID})
		check(t, old.Rollback(ctx))
		check(t, err)
		if drained {
			t.Fatalf("signaled with %s snapshot", isolation)
		}
		check(t, qgis.Ping(ctx))
	}
	check(t, qgis.Ping(ctx))
	credential = request(4, 5, "setup", maintainer)
	credential.Verifier = setup.Verifier
	reject(credential)
	for range 2 {
		if v := apply(reset); !v.Terminated || v.Enabled || v.Drift {
			t.Fatal(v)
		}
	}
	if err = qgis.Ping(ctx); err == nil {
		t.Fatal("session survived reset")
	}
	apply(credential)
	reject(reset)
	// Autoanalyze holds a virtual transaction without a user ID. Block it
	// inside an expression index so it overlaps both drain and inspection.
	func() {
		apply(request(6, 1, "create", reader))
		sql(`CREATE TABLE maintenance(i integer) WITH (autovacuum_analyze_threshold=0,autovacuum_analyze_scale_factor=0);
 CREATE FUNCTION maintenance_value(i integer) RETURNS integer LANGUAGE plpgsql IMMUTABLE AS $$
 BEGIN
 IF EXISTS(SELECT FROM pg_stat_activity WHERE pid=pg_backend_pid() AND usesysid IS NULL) THEN
 PERFORM pg_advisory_xact_lock(748211);
 END IF;
 RETURN i;
 END $$;
 CREATE INDEX ON maintenance(maintenance_value(i));`)
		gate, err := admin.Begin(ctx)
		check(t, err)
		defer func() { _ = gate.Rollback(ctx) }()
		_, err = gate.Exec(ctx, "SELECT pg_advisory_xact_lock(748211)")
		check(t, err)
		sql("INSERT INTO maintenance SELECT generate_series(1,200)")
		wait, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		for {
			var busy bool
			check(t, admin.QueryRow(wait, `SELECT EXISTS(SELECT FROM pg_stat_activity a JOIN pg_locks l USING(pid)
 WHERE backend_type='autovacuum worker' AND usesysid IS NULL AND datid IS NOT NULL
 AND l.locktype='advisory' AND l.objid=748211 AND NOT granted)`).Scan(&busy))
			if busy {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !apply(request(6, 2, "disable", "")).Terminated || !apply(request(6, 0, "inspect", "")).Terminated {
			t.Fatal("maintenance blocked suspension")
		}
		apply(request(6, 3, "reenable", reader))
	}()
	sql("CREATE DATABASE pending")
	sql("CREATE DATABASE later")
	// A different client's unpublished startup blocks setup before the
	// credential changes. No receipt or password may be written.
	func() {
		publish, cleanup := holdStartup(t, ctx, admin, login, "later")
		defer cleanup()
		blocked := request(6, 4, "setup", reader)
		blocked.Verifier = verifier(t, rand.Text())
		if _, err := Apply(ctx, executor, blocked); err != ErrSetupBlocked {
			t.Fatalf("expected explicit pre-change refusal, got %v", err)
		}
		var unchanged bool
		check(t, admin.QueryRow(ctx, `SELECT NOT rolcanlogin AND rolpassword IS NULL
			AND NOT EXISTS (SELECT FROM atlas_iam.receipts WHERE operation=$1)
			FROM pg_authid WHERE rolname='atlas_qgis_6'`, blocked.OperationID).Scan(&unchanged))
		if !unchanged {
			t.Fatal("setup changed credentials before termination was verified")
		}
		check(t, publish().Ping(ctx))
		fresh := request(6, 5, "setup", reader)
		fresh.Verifier = verifier(t, rand.Text())
		if !apply(fresh).Enabled {
			t.Fatal("fresh setup blocked after publication")
		}
		reject(blocked)
	}()
	// Exercise the startup barrier across databases and independent calls.
	func() {
		apply(request(5, 1, "create", reader))
		enable := request(5, 2, "setup", reader)
		enable.Verifier = setup.Verifier
		apply(enable)
		cfg5 := login.Copy()
		cfg5.User = "atlas_qgis_5"
		suspend := request(5, 3, "disable", "")
		tx, err := executor.Begin(ctx)
		check(t, err)
		defer func() { _ = tx.Rollback(ctx) }()
		savepoint, err := tx.Begin(ctx)
		check(t, err)
		state, err := dbtargetdb.New(savepoint).ApplyChange(ctx, dbtargetdb.ApplyChangeParams{Employee: 5, Operation: suspend.OperationID, Generation: 3, Action: "disable"})
		check(t, err)
		check(t, savepoint.Commit(ctx))
		if state != "drain" {
			t.Fatal(state)
		}
		op := dbtargetdb.DrainParams{Employee: 5, Operation: suspend.OperationID}
		ok, err := dbtargetdb.New(tx).Drain(ctx, op)
		check(t, err)
		if ok {
			t.Fatal("drain ran before suspension commit")
		}
		// The backend starts after the receipt timestamp but before NOLOGIN commits.
		publish, closeEarly := holdStartup(t, ctx, admin, cfg5, "pending")
		defer closeEarly()
		check(t, tx.Commit(ctx))
		q := dbtargetdb.New(executor)
		assertPending := func() {
			t.Helper()
			ok, err := q.Drain(ctx, op)
			check(t, err)
			var stage string
			check(t, admin.QueryRow(ctx, "SELECT stage FROM atlas_iam.receipts WHERE operation=$1", suspend.OperationID).Scan(&stage))
			if ok || stage != "drain" {
				t.Fatalf("unpublished session escaped drain, receipt %s", stage)
			}
			if apply(request(5, 0, "inspect", "")).Terminated {
				t.Fatal("unverified termination")
			}
		}
		assertPending()
		// A later, unrelated startup cannot grow the pending set indefinitely.
		publishOther, closeOther := holdStartup(t, ctx, admin, login, "later")
		defer closeOther()
		assertPending()
		client := publish()
		check(t, client.Ping(ctx))
		ok, err = q.Drain(ctx, op)
		check(t, err)
		if !ok || client.Ping(ctx) == nil {
			t.Fatal("drain did not verify target exit")
		}
		check(t, publishOther().Ping(ctx))
		if v := apply(suspend); !v.Terminated || v.Enabled {
			t.Fatal(v)
		}
		// Simulate an administrator briefly restoring access outside Atlas.
		sql(`DO $$ BEGIN
            EXECUTE format('ALTER ROLE atlas_qgis_5 LOGIN PASSWORD %L',
                (SELECT rolpassword FROM pg_authid WHERE rolname='atlas_qgis_4'));
        END $$`)
		restore, closeRestored := holdStartup(t, ctx, admin, cfg5, "pending")
		defer closeRestored()
		sql("ALTER ROLE atlas_qgis_5 NOLOGIN PASSWORD NULL")
		if v := apply(request(5, 0, "inspect", "")); v.Terminated || !v.Unresolved {
			t.Fatal("unpublished restored session hidden")
		}
		reject(request(5, 4, "reenable", reader))
		restored := restore()
		check(t, restored.Ping(ctx))
		if apply(request(5, 0, "inspect", "")).Terminated {
			t.Fatal("restored session hidden")
		}
		reject(request(5, 4, "reenable", reader))
		apply(request(5, 4, "disable", ""))
		if restored.Ping(ctx) == nil {
			t.Fatal("restored session survived")
		}
		apply(request(5, 5, "reenable", reader))
	}()
	deny("atlas_iam_executor", "DELETE FROM atlas_iam.events")
	deny("atlas_role_owner", "UPDATE atlas_iam.events SET generation=1")
	deny("atlas_signal_owner", "DELETE FROM atlas_iam.events")
	var managed, observed int
	var audit string
	check(t, admin.QueryRow(ctx, `SELECT count(*) FILTER (WHERE operation=$1),
        count(*) FILTER (WHERE origin='observed' AND employee=1),
        jsonb_agg(e)::text FROM atlas_iam.events e`, reset.OperationID).Scan(&managed, &observed, &audit))
	if managed != 1 || observed < 4 || strings.Contains(audit, canary) || strings.Contains(audit, setup.Verifier) || strings.Contains(audit, "GRANT") {
		t.Fatal("unsafe or incomplete reference audit")
	}
	// Restore the older registry without restoring cluster roles. The new
	// database OID must quarantine even a matching name and login OID.
	admin.Reset()
	executor.Reset()
	check(t, container.Snapshot(ctx))
	apply(request(4, 6, "disable", ""))
	// The original database still has its pinned OID. Losing the binding
	// alone must block changes, even a normally permitted containment.
	sql("DELETE FROM atlas_iam.binding")
	reject(request(4, 7, "disable", ""))
	admin.Reset()
	executor.Reset()
	check(t, container.Restore(ctx))
	// The snapshot restores the binding. Containment tolerates login drift,
	// so its refusal here isolates the changed database OID.
	var changed bool
	check(t, admin.QueryRow(ctx, "SELECT database_id<>oid FROM atlas_iam.binding,pg_database WHERE datname=current_database()").Scan(&changed))
	if !changed {
		t.Fatal("restore did not replace the database")
	}
	reject(request(4, 7, "disable", ""))
	reject(request(4, 7, "reenable", reader))
	check(t, admin.QueryRow(ctx, "SELECT rolcanlogin FROM pg_roles WHERE rolname='atlas_qgis_4'").Scan(&enabled))
	if enabled {
		t.Fatal("restore reopened login")
	}
	logs, err := container.Logs(ctx)
	check(t, err)
	defer func() { _ = logs.Close() }()
	output, err := io.ReadAll(logs)
	check(t, err)
	if !strings.Contains(string(output), "invalid input syntax for type uuid") || !strings.Contains(string(output), "apply_change") || strings.Contains(string(output), canary) || strings.Contains(string(output), setup.Verifier) {
		t.Fatal("missing statement evidence or credential leaked")
	}
}

// Hold the database's object lock through a reversible rename. PostgreSQL
// takes the conflicting RowExclusiveLock after checking LOGIN and before it
// publishes usesysid. Observe the actual blocked backend instead of sleeping.
func holdStartup(t *testing.T, ctx context.Context, admin *pgxpool.Pool, cfg *pgx.ConnConfig, database string) (release func() *pgx.Conn, cleanup func()) {
	t.Helper()
	gate, err := admin.Begin(ctx)
	check(t, err)
	_, err = gate.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{database}.Sanitize()+" RENAME TO "+pgx.Identifier{database + "_held"}.Sanitize())
	if err != nil {
		_ = gate.Rollback(ctx)
		t.Fatal(err)
	}
	c := cfg.Copy()
	c.Database = database
	wait, stop := context.WithTimeout(ctx, 20*time.Second)
	done := make(chan struct{})
	var conn *pgx.Conn
	var connectErr error
	go func() { defer close(done); conn, connectErr = pgx.ConnectConfig(wait, c) }()
	cleanup = func() {
		stop()
		_ = gate.Rollback(ctx)
		<-done
		if conn != nil {
			_ = conn.Close(ctx)
		}
	}
	defer func() {
		if release == nil {
			cleanup()
		}
	}()
	for {
		var paused bool
		_, err = gate.Exec(wait, "SELECT pg_stat_clear_snapshot()")
		check(t, err)
		check(t, gate.QueryRow(wait, `SELECT EXISTS (SELECT FROM pg_stat_activity a
 JOIN pg_locks l USING(pid) WHERE pg_backend_pid()=ANY(pg_blocking_pids(a.pid))
 AND a.backend_type='client backend' AND a.usesysid IS NULL AND a.datid IS NULL AND l.locktype='virtualxid' AND l.granted)`).Scan(&paused))
		if paused {
			break
		}
		select {
		case <-done:
			t.Fatalf("startup passed lock: %v", connectErr)
		case <-wait.Done():
			t.Fatal(wait.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	return func() *pgx.Conn {
		t.Helper()
		check(t, gate.Rollback(ctx))
		<-done
		check(t, connectErr)
		return conn
	}, cleanup
}
