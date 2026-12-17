package dbaccess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbcredential"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/iamtest"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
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
	c, cfg := iamtest.Start(t, ctx, "atlas")
	dsn := cfg.ConnConfig.ConnString()
	t.Setenv("ATLAS_IAM_AUTHORITY_PASSWORD", "api-proof")
	t.Setenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD", "worker-proof")
	must(migrations.Up(ctx, migrations.Atlas, dsn))
	pool := func(name, user string) *pgxpool.Pool {
		cfg, err := pgxpool.ParseConfig(dsn)
		must(err)
		cfg.ConnConfig.Database = name
		if user != "" {
			cfg.ConnConfig.User = user
			cfg.ConnConfig.Password = user + "-fixture"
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
	exec(owner, `CREATE ROLE atlas_api;CREATE ROLE atlas_iam_authority LOGIN PASSWORD 'api-proof';
 CREATE ROLE atlas_iam_worker_authority LOGIN PASSWORD 'worker-proof';CREATE ROLE atlas_iam LOGIN PASSWORD 'atlas_iam-fixture';CREATE ROLE atlas_iam_worker LOGIN PASSWORD 'atlas_iam_worker-fixture';
 CREATE ROLE atlas_iam_executor LOGIN PASSWORD 'atlas_iam_executor-fixture';CREATE ROLE reference_reader;CREATE ROLE reference_maintainer;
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
	created := request("create", reader)
	process(created)
	employee := manager
	employee.EmployeeID, employee.Subject = 3, "u3"
	verifier, ok := dbcredential.Verifier("fixture-reader-passphrase")
	if !ok {
		t.Fatal("verifier")
	}
	enabled, err := Redeem(ctx, worker, employee, Redemption{Action: "setup", Version: created.Version, OperationID: created.OperationID, Key: "setup"}, verifier, run)
	must(err)
	check(ref, "SELECT enabled AND member_of='reference_reader' FROM atlas_iam.accounts WHERE employee=3")
	deny := func(db *pgxpool.Pool, statement string) {
		t.Helper()
		tx, err := db.Begin(ctx)
		must(err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, statement)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Errorf("missing privilege rejection for %s: %v", statement, err)
		}
	}
	for _, runtime := range []*pgxpool.Pool{api, worker} {
		for _, statement := range []string{
			"UPDATE atlas_auth.database_operations SET current_intent=false WHERE current_intent",
			"UPDATE atlas_auth.database_operations SET recovery='',state='pending' WHERE current_intent",
			"INSERT INTO atlas_auth.database_operations(user_id,generation,action,urgent,desired,desired_group) VALUES(3,3,'disable',true,'disabled','')",
			`INSERT INTO atlas_auth.database_operations(user_id,generation,actor_id,actor_link,key_hash,request_hash,action,urgent,desired,desired_group)
 SELECT 3,3,1,id,sha256('key'),sha256('req'),'assign',false,'enabled','reference_maintainer' FROM atlas_auth.external_identities WHERE user_id=1`,
			"UPDATE atlas_auth.users SET status='inactive' WHERE id=3",
			"INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(3,3)",
			"INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES(1,'fixture','extra')",
			"INSERT INTO audit.iam_events(actor_id,actor_kind,target_type,target_id,action,outcome) VALUES(1,'employee','employee','3','database_assign','success')",
			"SELECT atlas_auth.suspend_database(3,operation_id) FROM atlas_auth.database_operations WHERE current_intent",
			"UPDATE atlas_auth.database_authorizations SET operation_id=gen_random_uuid()",
			"DELETE FROM atlas_auth.transaction_approvals",
			"SELECT atlas_auth.hold_restored(user_id,operation_id) FROM atlas_auth.database_operations WHERE current_intent",
			"SELECT set_config('atlas.approval_nonce','fixture',true);UPDATE atlas_auth.database_operations SET current_intent=false WHERE current_intent",
			"SET ROLE atlas_iam_authority", "SET ROLE atlas_iam_worker_authority",
		} {
			deny(runtime, statement)
		}
	}
	// The other authority must not be able to evict a live approval by
	// reusing its backend PID. Exercise both authenticated connections.
	for _, login := range []string{"atlas_iam_authority", "atlas_iam_worker_authority"} {
		config := api.Config()
		config.ConnConfig.User = login
		config.ConnConfig.Password = os.Getenv(strings.ToUpper(login) + "_PASSWORD")
		authority, err := pgxpool.NewWithConfig(ctx, config)
		must(err)
		_, err = authority.Exec(ctx, `SELECT atlas_auth.approve_transaction('test',123456789,sha256('fixture'),jsonb_build_object('Scope','audit'))`)
		authority.Close()
		must(err)
	}
	check(owner, "SELECT count(DISTINCT login)=2 FROM atlas_auth.transaction_approvals WHERE backend=123456789")
	// Changing a sealed command or losing its approval during restore
	// must stop the real worker before it contacts Reference.
	actions = nil
	exec(owner, "UPDATE atlas_auth.database_operations SET desired_group='reference_maintainer',next_check=now() WHERE current_intent")
	if err := Process(ctx, worker, enabled.OperationID, run); err == nil || len(actions) > 0 {
		t.Fatal("altered approval dispatched", actions)
	}
	exec(owner, "UPDATE atlas_auth.database_operations SET desired_group='reference_reader' WHERE current_intent")
	process(enabled)
	if latest().OperationID != enabled.OperationID {
		t.Fatal("unapproved change")
	}
	check(ref, "SELECT enabled AND member_of='reference_reader' FROM atlas_iam.accounts WHERE employee=3")

	// Roll back only Atlas after the target commits. The worker must remember
	// dispatch even if the failed transaction cannot save any outcome.
	grant := request("assign", "reference_maintainer")
	exec(owner, `CREATE FUNCTION inject_loss() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'lost result'; END$$;
 CREATE TRIGGER inject_loss BEFORE UPDATE OF observed ON atlas_auth.database_operations FOR EACH ROW EXECUTE FUNCTION inject_loss()`)
	if err := Process(ctx, worker, grant.OperationID, run); err == nil {
		t.Fatal("missing failure injection")
	}
	check(ref, "SELECT enabled AND member_of='reference_maintainer' FROM atlas_iam.accounts WHERE employee=3")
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
	check(owner, "SELECT source='containment' AND cause IS NOT NULL FROM atlas_auth.database_authorizations JOIN atlas_auth.database_operations USING(operation_id) WHERE current_intent")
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
	exec(owner, "REVOKE ALL ON DATABASE atlas FROM PUBLIC; GRANT CONNECT ON DATABASE atlas TO atlas_iam,atlas_iam_worker,atlas_iam_authority,atlas_iam_worker_authority")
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
	check(owner, "SELECT source='reconciliation' AND cause IS NOT NULL FROM atlas_auth.database_authorizations JOIN atlas_auth.database_operations USING(operation_id) WHERE current_intent")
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

	// A genuine lifecycle decision remains effective across redelivery.
	active := request("reenable", reader)
	process(active)
	_, err = Redeem(ctx, worker, employee, Redemption{Action: "setup", Version: active.Version, OperationID: active.OperationID, Key: "again"}, verifier, run)
	must(err)
	check(ref, "SELECT enabled AND member_of='reference_reader' FROM atlas_iam.accounts WHERE employee=3")
	var version int64
	must(owner.QueryRow(ctx, "SELECT version FROM atlas_auth.users WHERE id=3").Scan(&version))
	inactive, err := lifecycle.Apply(ctx, api, nil, manager, lifecycle.Change{Key: "offboard", Action: "deactivate", UserID: 3, Version: version})
	must(err)
	off := latest()
	if off.Desired != "disabled" || off.State != "pending" {
		t.Fatal(off)
	}
	deny(api, "UPDATE atlas_auth.users SET status='active' WHERE id=3")
	deny(worker, "UPDATE atlas_auth.database_suspensions SET state='confirmed' WHERE user_id=3")
	deny(worker, "SELECT atlas_auth.reconcile_suspension(operation_id,1000) FROM atlas_auth.database_operations WHERE current_intent")
	check(owner, "SELECT source='offboarding' AND cause IS NOT NULL FROM atlas_auth.database_authorizations JOIN atlas_auth.database_operations USING(operation_id) WHERE current_intent")
	process(off)
	process(off)
	check(owner, "SELECT state='confirmed' FROM atlas_auth.database_suspensions WHERE user_id=3")
	check(ref, "SELECT NOT enabled AND member_of='' FROM atlas_iam.accounts WHERE employee=3")

	_, err = lifecycle.Apply(ctx, api, nil, manager, lifecycle.Change{Key: "reactivate", Action: "reactivate", UserID: 3, Version: inactive.Version})
	must(err)
	exec(owner, "INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(3,1)")
	employee.AuthenticatedAt = time.Now()
	// Simulate a restored pre-approval ledger using the fixture owner. Neither
	// plausible attribution nor a service flag may authorize even inspection.
	for _, row := range []string{
		"2,2,sha256('fake'),sha256('request'),'reenable',false,'setup','reference_maintainer'",
		"NULL,NULL,NULL,NULL,'disable',true,'disabled',''",
	} {
		exec(owner, `UPDATE atlas_auth.database_operations SET current_intent=false WHERE current_intent;
 INSERT INTO atlas_auth.database_operations(user_id,generation,actor_id,actor_link,key_hash,request_hash,action,urgent,desired,desired_group)
 SELECT 3,max(generation)+1,`+row+` FROM atlas_auth.database_operations WHERE user_id=3`)
		var invalid string
		must(owner.QueryRow(ctx, "SELECT operation_id::text FROM atlas_auth.database_operations WHERE current_intent").Scan(&invalid))
		actions = nil
		for range 2 {
			if err := Process(ctx, worker, invalid, run); err == nil || len(actions) != 0 {
				t.Fatal("unapproved restore dispatched", actions)
			}
		}
		check(ref, "SELECT NOT enabled AND member_of='' FROM atlas_iam.accounts WHERE employee=3")
	}
	exec(owner, "SELECT atlas_auth.hold_restored(user_id,operation_id) FROM atlas_auth.database_operations WHERE current_intent")
	process(latest())
	check(owner, "SELECT source='operator' FROM atlas_auth.database_authorizations JOIN atlas_auth.database_operations USING(operation_id) WHERE current_intent")

	// Reproduce a sequential scan over legacy applied history. Verify only
	// the selected predecessor, and never fall back from an unsealed one.
	exec(owner, `UPDATE atlas_auth.database_operations d SET state='applied'
 WHERE NOT EXISTS (SELECT FROM atlas_auth.database_authorizations a WHERE a.operation_id=d.operation_id)`)
	worker.Close()
	slow := worker.Config()
	slow.ConnConfig.RuntimeParams["enable_indexscan"] = "off"
	slow.ConnConfig.RuntimeParams["enable_bitmapscan"] = "off"
	worker, err = pgxpool.NewWithConfig(ctx, slow)
	must(err)
	renewed := request("reenable", reader)
	process(renewed)
	_, err = Redeem(ctx, worker, employee, Redemption{Action: "setup", Version: renewed.Version, OperationID: renewed.OperationID, Key: "after-recovery"}, verifier, run)
	must(err)
	check(ref, "SELECT enabled AND member_of='reference_reader' FROM atlas_iam.accounts WHERE employee=3")
	// A nested owner transaction assigns a subtransaction ID to the effect.
	// The suspension must still bind to the exact deactivation.
	tx, err := owner.Begin(ctx)
	must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SAVEPOINT maintenance; UPDATE atlas_auth.users SET status='inactive' WHERE id=3")
	must(err)
	var bound bool
	must(tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM atlas_auth.database_operations d
	    JOIN atlas_auth.database_authorizations a USING(operation_id)
	    JOIN atlas_auth.users u ON u.id=d.user_id WHERE d.user_id=3 AND d.current_intent
	    AND a.source='offboarding' AND a.cause=u.deactivation_id)`).Scan(&bound))
	if !bound {
		t.Fatal("owner savepoint lost suspension authorization")
	}
	must(tx.Rollback(ctx))
	process(request("disable", ""))
	blocked := request("reenable", reader)
	exec(owner, `DELETE FROM atlas_auth.database_authorizations WHERE operation_id=(
 SELECT operation_id FROM atlas_auth.database_operations WHERE state='applied' ORDER BY generation DESC LIMIT 1)`)
	actions = nil
	if err := Process(ctx, worker, blocked.OperationID, run); err == nil || len(actions) != 1 || actions[0] != "inspect" {
		t.Fatal("unapproved predecessor accepted", actions)
	}
	check(ref, "SELECT NOT enabled AND member_of='' FROM atlas_iam.accounts WHERE employee=3")
}
