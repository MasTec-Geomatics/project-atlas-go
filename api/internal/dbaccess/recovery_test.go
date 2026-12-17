package dbaccess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Atlas and Reference commit separately. Exercise the actual restricted
// services and durable target receipts, including an Atlas-only restore.
func TestIAMRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	must(err)
	defer func() { must(c.Terminate(context.Background())) }()
	dsn, err := c.ConnectionString(ctx, "sslmode=disable")
	must(err)
	must(migrations.Up(ctx, migrations.Atlas, dsn))
	pool := func(name, user string) *pgxpool.Pool {
		cfg, err := pgxpool.ParseConfig(dsn)
		must(err)
		cfg.ConnConfig.Database = name
		if user != "" {
			cfg.ConnConfig.User = user
			cfg.ConnConfig.Password = "fixture"
		}
		p, err := pgxpool.NewWithConfig(ctx, cfg)
		must(err)
		return p
	}
	owner := pool("atlas", "")
	exec := func(db *pgxpool.Pool, s string) { t.Helper(); _, err := db.Exec(ctx, s); must(err) }
	check := func(db *pgxpool.Pool, s string) {
		t.Helper()
		var ok bool
		must(db.QueryRow(ctx, s).Scan(&ok))
		if !ok {
			t.Fatal(s)
		}
	}
	script := func(db *pgxpool.Pool, name string) {
		b, err := os.ReadFile("../../../deploy/local/" + name + ".sql")
		must(err)
		exec(db, string(b))
	}
	exec(owner, "CREATE DATABASE reference")
	exec(owner, `CREATE ROLE atlas_api;CREATE ROLE atlas_iam LOGIN PASSWORD 'fixture';CREATE ROLE atlas_iam_worker LOGIN PASSWORD 'fixture';
 CREATE ROLE atlas_iam_executor LOGIN PASSWORD 'fixture';CREATE ROLE reference_reader;CREATE ROLE reference_maintainer;
 REVOKE ALL ON DATABASE atlas,reference FROM PUBLIC;
 GRANT CONNECT ON DATABASE atlas TO atlas_iam; GRANT CONNECT ON DATABASE reference TO atlas_iam_executor,reference_reader,reference_maintainer;
 INSERT INTO atlas_auth.users(name,email,status) SELECT 'u'||i,'test@example.org','active' FROM generate_series(1,3) i;
 INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'fixture',name FROM atlas_auth.users;
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3),(2,3),(3,1);
 INSERT INTO atlas_auth.bootstrap(user_id) VALUES(1);INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;`)
	script(owner, "atlas-grants")
	script(owner, "iam-control")
	ref := pool("reference", "")
	defer ref.Close()
	script(ref, "iam-target")
	target := pool("reference", "atlas_iam_executor")
	defer target.Close()
	api, worker := pool("atlas", "atlas_iam"), pool("atlas", "atlas_iam_worker")
	closeAtlas := func() { owner.Close(); api.Close(); worker.Close() }
	defer func() { closeAtlas() }()
	manager := identity.Subject{EmployeeID: 1, Issuer: "fixture", Subject: "u1", ExpiresAt: time.Now().Add(time.Hour), AuthenticatedAt: time.Now()}
	latest := func() Status { t.Helper(); r, err := Read(ctx, api, manager, 3); must(err); return r }
	request := func(action, group string) Status {
		t.Helper()
		v := latest().Version
		r, err := Request(ctx, api, manager, Change{UserID: 3, Version: v, Key: fmt.Sprintf("%s-%d", action, v), Action: action, Group: group})
		must(err)
		return r
	}
	due := func() {
		exec(owner, "UPDATE atlas_auth.database_operations SET next_check=clock_timestamp() WHERE current_intent")
	}
	var actions []string
	run := func(ctx context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		actions = append(actions, r.Action)
		return dbtarget.Apply(ctx, target, r)
	}
	process := func(o Status) { t.Helper(); must(Process(ctx, worker, o.OperationID, run)) }
	unavailable := func(o Status) {
		t.Helper()
		err := Process(ctx, worker, o.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
			if r.Action != "inspect" {
				t.Errorf("unexpected mutation during outage: %s", r.Action)
			}
			return dbtarget.Observation{}, errors.New("offline")
		})
		if err == nil {
			t.Fatal("unverified operation acknowledged")
		}
	}
	const reader = "reference_reader"
	process(request("create", reader))
	// Roll back only Atlas after the target commits. The worker must remember
	// dispatch even if the failed transaction cannot save any outcome.
	grant := request("assign", "reference_maintainer")
	exec(owner, `CREATE FUNCTION inject_loss() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'lost result'; END$$;
 CREATE TRIGGER inject_loss BEFORE UPDATE OF observed ON atlas_auth.database_operations FOR EACH ROW EXECUTE FUNCTION inject_loss()`)
	if err := Process(ctx, worker, grant.OperationID, run); err == nil {
		t.Fatal("missing failure injection")
	}
	check(ref, "SELECT member_of='reference_maintainer' FROM atlas_iam.accounts WHERE employee=3")
	exec(owner, "DROP TRIGGER inject_loss ON atlas_auth.database_operations;DELETE FROM atlas_auth.user_roles WHERE user_id=1")
	manager.EmployeeID, manager.Subject = 2, "u2"
	unavailable(grant)
	if r := latest(); r.Observed != "unknown" || r.State == "denied" || r.Recovery != "inspect_revoked" {
		t.Fatal(r)
	}
	due()
	if err := Process(ctx, worker, grant.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		if r.Action != "inspect" {
			t.Fatal("replayed revoked grant")
		}
		return dbtarget.Observation{Drift: true}, nil
	}); err == nil || latest().Recovery != "review_binding" {
		t.Fatal("binding escalation missing", latest())
	}
	// Restored manager privileges cannot revive this attempted grant.
	exec(owner, "INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3)")
	due()
	actions = nil
	if err := Process(ctx, worker, grant.OperationID, run); err == nil {
		t.Fatal("uncontained effect acknowledged")
	}
	if len(actions) != 1 || actions[0] != "inspect" {
		t.Fatal(actions)
	}
	hold := latest()
	if hold.Desired != "disabled" || hold.State != "pending" {
		t.Fatal(hold)
	}
	process(grant)
	if latest().OperationID != hold.OperationID {
		t.Fatal("duplicate containment")
	}
	// Simulate losing Atlas confirmation after Reference completes the drain.
	if err := Process(ctx, worker, hold.OperationID, func(ctx context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		o, err := run(ctx, r)
		if r.Action == "disable" {
			o.Terminated, o.Unresolved = false, true
		}
		return o, err
	}); err == nil {
		t.Fatal("unresolved suspension acknowledged")
	}
	check(owner, "SELECT state='failed' AND observed='unknown' AND NOT termination_receipt AND next_check>clock_timestamp() FROM atlas_auth.database_operations WHERE current_intent")
	actions = nil
	process(hold)
	if len(actions) != 0 {
		t.Fatal("bypassed backoff", actions)
	}
	due()
	process(hold)
	if len(actions) != 1 || actions[0] != "inspect" || latest().OperationID != hold.OperationID {
		t.Fatal("repeated disable", actions)
	}
	check(ref, "SELECT NOT enabled AND member_of='' FROM atlas_iam.accounts WHERE employee=3")
	check(owner, "SELECT count(*)=1 FROM audit.iam_events WHERE reason_code='containment'")
	due()
	if r := latest(); r.Terminated || r.Observed != "unknown" || !r.TerminationReceipt || r.Verification != "expired" {
		t.Fatal(r)
	}
	process(hold)
	if r := latest(); !r.Terminated || r.Verification != "fresh" {
		t.Fatal(r)
	}
	due()
	// An unresolved startup is missing evidence, not proof of renewed access.
	if err := Process(ctx, worker, hold.OperationID, func(ctx context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		o, err := run(ctx, r)
		o.Terminated, o.Unresolved = false, true
		return o, err
	}); err == nil || latest().OperationID != hold.OperationID || latest().Terminated || latest().Drift || latest().Observed != "unknown" {
		t.Fatal("unresolved startup triggered false containment", latest())
	}
	due()
	unavailable(hold)
	if r := latest(); r.Terminated || r.Observed != "unknown" || !r.TerminationReceipt || r.Verification != "unavailable" {
		t.Fatal(r)
	}
	reenable := request("reenable", reader)
	unavailable(reenable)
	check(ref, "SELECT member_of='' FROM atlas_iam.accounts WHERE employee=3")
	due()
	process(reenable)
	if latest().State != "applied" {
		t.Fatal(latest())
	}
	// Restore Atlas to the setup generation while Reference keeps later changes.
	closeAtlas()
	must(c.Snapshot(ctx))
	reopen := func() {
		owner = pool("atlas", "")
		api = pool("atlas", "atlas_iam")
		worker = pool("atlas", "atlas_iam_worker")
	}
	reopen()
	process(request("disable", ""))
	process(request("reenable", reader))
	ahead := latest()
	closeAtlas()
	must(c.Restore(ctx))
	reopen()
	// Testcontainers recreates the database with default PUBLIC access.
	check(ref, "SELECT has_database_privilege('atlas_qgis_3','atlas','CONNECT')")
	exec(owner, "REVOKE ALL ON DATABASE atlas FROM PUBLIC; GRANT CONNECT ON DATABASE atlas TO atlas_iam,atlas_iam_worker")
	if latest().Version != reenable.Version {
		t.Fatal("snapshot not restored")
	}
	recovery := request("disable", "")
	unavailable(recovery)
	if latest().Recovery != "verify_suspension" || latest().Version != recovery.Version || latest().Observed != "unknown" {
		t.Fatal(latest())
	}
	due()
	actions = nil
	process(recovery)
	replacement := latest()
	if len(actions) != 1 || actions[0] != "inspect" || replacement.Version != ahead.Version+1 || replacement.Desired != "disabled" || replacement.OperationID == recovery.OperationID {
		t.Fatal(actions, replacement)
	}
	process(recovery)
	process(replacement)
	process(replacement)
	if r := latest(); r.State != "applied" || !r.Terminated {
		t.Fatal(r)
	}
	check(ref, fmt.Sprintf("SELECT generation=%d AND NOT enabled AND member_of='' FROM atlas_iam.accounts WHERE employee=3", replacement.Version))
	check(owner, "SELECT count(*)=1 FROM audit.iam_events WHERE reason_code='generation_reconciled'")
	if _, err := api.Exec(ctx, "SELECT atlas_auth.reconcile_suspension($1,1000)", replacement.OperationID); err == nil {
		t.Fatal("API advanced generation")
	}
	if _, err := worker.Exec(ctx, "SELECT atlas_auth.reconcile_suspension($1,1000)", reenable.OperationID); err == nil {
		t.Fatal("advanced superseded grant")
	}
}
