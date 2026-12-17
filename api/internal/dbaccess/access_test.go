package dbaccess

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/dbtarget"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestDatabaseAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	c, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if c != nil {
		t.Cleanup(func() {
			cl, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			if err := c.Terminate(cl); err != nil {
				t.Error(err)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	dsn, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	pool := func(role string) *pgxpool.Pool {
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			cfg.ConnConfig.User = role
			cfg.ConnConfig.Password = "fixture"
		}
		db, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		return db
	}
	owner := pool("")
	exec := func(s string) {
		t.Helper()
		if _, err := owner.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	check := func(s string, args ...any) {
		t.Helper()
		var ok bool
		if err := owner.QueryRow(ctx, s, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v", s, err)
		}
	}
	t.Setenv("ATLAS_IAM_AUTHORITY_PASSWORD", "api-proof")
	t.Setenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD", "worker-proof")
	exec(`CREATE ROLE atlas_iam LOGIN PASSWORD 'fixture'; CREATE ROLE atlas_api; CREATE ROLE atlas_iam_worker LOGIN PASSWORD 'fixture';
 CREATE ROLE atlas_iam_authority LOGIN PASSWORD 'api-proof';
 CREATE ROLE atlas_iam_worker_authority LOGIN PASSWORD 'worker-proof';
 INSERT INTO atlas_auth.users(name,email,status) SELECT 'u'||i,'test@example.org','active' FROM generate_series(1,3) i;
 INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'fixture',name FROM atlas_auth.users;
 INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES(3,'fixture','extra'),(3,'fixture','old');
 INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3),(2,3),(3,1);
 INSERT INTO atlas_auth.bootstrap(user_id) VALUES(1);
 INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;`)
	for _, f := range []string{"atlas-grants", "iam-control"} {
		b, err := os.ReadFile("../../../deploy/local/" + f + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
	}
	db, worker := pool("atlas_iam"), pool("atlas_iam_worker")
	actor := func(id int64, name string) identity.Subject {
		return identity.Subject{EmployeeID: id, Issuer: "fixture", Subject: name, ExpiresAt: time.Now().Add(time.Hour), AuthenticatedAt: time.Now()}
	}
	admin, employee := actor(1, "u1"), actor(3, "u3")
	request := func(a identity.Subject, r Change, want error) Status {
		t.Helper()
		s, err := Request(ctx, db, a, r)
		if !errors.Is(err, want) {
			t.Fatalf("%s: %+v %v, want %v", r.Action, s, err, want)
		}
		return s
	}
	const reader = "reference_reader"
	create := Change{UserID: 3, Action: "create", Key: strings.Repeat("é", 64), Group: reader}
	request(employee, create, ErrDenied)
	request(admin, Change{UserID: 1, Action: "create", Key: "self"}, ErrDenied)
	request(admin, Change{UserID: 3, Action: "create", Key: create.Key + "1"}, ErrInvalid)
	if _, err := db.Exec(ctx, `INSERT INTO atlas_auth.database_operations(user_id,generation,actor_id,actor_link,key_hash,request_hash,action,urgent,desired,desired_group) VALUES(3,1,1,1,sha256('a'),sha256('b'),'create',true,'setup','reference_reader')`); err == nil {
		t.Fatal("forged urgency accepted")
	}
	s := request(admin, create, nil)
	if s.Version != 1 || request(admin, create, nil).OperationID != s.OperationID {
		t.Fatal(s)
	}
	conflict := create
	conflict.Group = "reference_maintainer"
	request(admin, conflict, ErrConflict)
	request(admin, Change{UserID: 3, Version: 2, Action: "reset", Key: "stale"}, ErrConflict)
	jobs, err := Pending(ctx, worker)
	if err != nil || len(jobs) != 1 || jobs[0].OperationID != s.OperationID {
		t.Fatal(jobs, err)
	}
	calls := 0
	var last dbtarget.Observation
	run := func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		if r.Action == "inspect" {
			return last, nil
		}
		calls++
		last = dbtarget.Observation{OperationID: r.OperationID, Stage: "applied", Login: "atlas_qgis_3", Group: r.Group, Generation: r.Generation, Enabled: r.Action == "setup" || r.Action == "rotate", Terminated: true}
		return last, nil
	}
	process := func(op string) {
		t.Helper()
		if err := Process(ctx, worker, op, run); err != nil {
			t.Fatal(err)
		}
	}
	process("39db0332-2ff3-4194-8baa-97145bd2dca8")
	check("SELECT EXISTS(SELECT FROM audit.iam_events WHERE outcome='denied' AND reason_code='unknown_operation' AND correlation_id='39db0332-2ff3-4194-8baa-97145bd2dca8')")
	if calls != 0 {
		t.Fatal("forged intent executed")
	}
	process(s.OperationID)
	process(s.OperationID)
	if calls != 1 {
		t.Fatal("duplicate delivery")
	}
	redeem := func(a identity.Subject, r Redemption, want error) Status {
		t.Helper()
		before := calls
		result, err := Redeem(ctx, worker, a, r, "canary", run)
		if !errors.Is(err, want) || want != nil && before != calls {
			t.Fatalf("%s: %+v %v, want %v", r.Action, result, err, want)
		}
		return result
	}
	setup := Redemption{Action: "setup", Version: 1, OperationID: s.OperationID, Key: "one"}
	stale := employee
	stale.AuthenticatedAt = time.Now().Add(-time.Hour)
	redeem(stale, setup, identity.ErrUnauthenticated)
	redeem(admin, setup, ErrConflict)
	s = redeem(employee, setup, nil)
	if s.Observed != "enabled" || s.Version != 2 {
		t.Fatal(s)
	}
	redeem(employee, setup, ErrConflict)
	s = redeem(employee, Redemption{Action: "rotate", Version: 2, Key: "rotate"}, nil)
	if s.Version != 3 || s.Group != reader {
		t.Fatal(s)
	}
	// A failed periodic inspection must never retry a credential change.
	due := func() {
		exec("UPDATE atlas_auth.database_operations SET next_check=clock_timestamp() WHERE current_intent")
	}
	due()
	unavailable := func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		if r.Action != "inspect" {
			t.Errorf("replayed %s", r.Action)
		}
		return dbtarget.Observation{}, errors.New("canary")
	}
	for range 2 {
		if err := Process(ctx, worker, s.OperationID, unavailable); err == nil {
			t.Fatal("unavailable target accepted")
		}
		due()
	}
	if err := Process(ctx, worker, s.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		if r.Action != "inspect" {
			t.Errorf("replayed %s", r.Action)
		}
		return dbtarget.Observation{OperationID: s.OperationID, Stage: "applied", Login: s.Login, Group: s.Group, Enabled: true, Generation: s.Version}, nil
	}); err != nil {
		t.Fatal(err)
	}
	// Move the protected fixture clock and its binding together. Changing
	// only the timestamp would exercise tampering instead of expiry.
	expireSetup := func(id string) {
		t.Helper()
		tag, err := owner.Exec(ctx, `WITH expired AS (
            UPDATE atlas_auth.database_operations SET setup_until=clock_timestamp()
            WHERE operation_id=$1::text::uuid RETURNING *
        ) UPDATE atlas_auth.database_authorizations a SET binding=atlas_auth.operation_binding(d::atlas_auth.database_operations)
          FROM expired d WHERE d.operation_id=a.operation_id`, id)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("expire setup: %v, %v", tag, err)
		}
	}
	for _, action := range []string{"unlink", "recover", "expiry"} {
		s = request(admin, Change{UserID: 3, Version: s.Version, Action: "reset", Key: action}, nil)
		process(s.OperationID)
		if action == "expiry" {
			expireSetup(s.OperationID)
		} else {
			var version, link int64
			if err := owner.QueryRow(ctx, `SELECT u.version,i.id FROM atlas_auth.users u JOIN atlas_auth.external_identities i ON i.user_id=u.id WHERE u.id=3 AND i.subject IN ('extra','old') AND i.retired_at IS NULL ORDER BY i.id LIMIT 1`).Scan(&version, &link); err != nil {
				t.Fatal(err)
			}
			r := lifecycle.Change{UserID: 3, Key: action, Action: action, Version: version, LinkID: link}
			if action == "recover" {
				r.Issuer = "fixture"
				r.Subject = "new"
			}
			decision, err := lifecycle.Apply(ctx, db, nil, admin, r)
			if err != nil {
				t.Fatal(err)
			}
			if action == "recover" {
				_, err = lifecycle.Apply(ctx, db, nil, actor(0, "new"), lifecycle.Change{Action: "prove", Key: "prove", EnrollmentID: decision.EnrollmentID})
				if err != nil {
					t.Fatal(err)
				}
			}
			if decision.State == "awaiting_approval" || action == "recover" {
				_, err = lifecycle.Apply(ctx, db, nil, actor(2, "u2"), lifecycle.Change{UserID: 3, Action: "confirm", Key: action + "confirm", EnrollmentID: decision.EnrollmentID, Version: decision.Version})
				if err != nil {
					t.Fatal(err)
				}
			}
			employee = actor(3, "u3")
		}
		redeem(employee, Redemption{Action: "setup", Version: s.Version, OperationID: s.OperationID, Key: action}, ErrConflict)
	}
	s = request(admin, Change{UserID: 3, Version: s.Version, Action: "assign", Group: "reference_maintainer", Key: "upgrade"}, nil)
	exec("DELETE FROM atlas_auth.user_roles WHERE user_id=1")
	before := calls
	process(s.OperationID)
	if calls != before {
		t.Fatal("grant survived authority loss")
	}
	due()
	if err := Process(ctx, worker, s.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		if r.Action != "inspect" {
			t.Errorf("retried denied request %s", r.Action)
		}
		return dbtarget.Observation{OperationID: last.OperationID, Stage: "applied", Login: "atlas_qgis_3", Group: reader, Generation: s.Version - 1, Terminated: true}, nil
	}); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3)")
	request(admin, Change{UserID: 3, Version: s.Version, Action: "reset", Key: "denied"}, ErrConflict)
	s = request(admin, Change{UserID: 3, Version: s.Version, Action: "disable", Key: "stop"}, nil)
	exec("DELETE FROM atlas_auth.user_roles WHERE user_id=1")
	if err := Process(ctx, worker, s.OperationID, func(context.Context, dbtarget.Request) (dbtarget.Observation, error) {
		return dbtarget.Observation{}, errors.New("canary")
	}); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatal(err)
	}
	got, err := Read(ctx, db, employee, 0)
	if err != nil || got.Observed != "unknown" {
		t.Fatal(got, err)
	}
	before = calls
	process(s.OperationID)
	if calls != before {
		t.Fatal("duplicate delivery bypassed retry backoff")
	}
	due()
	process(s.OperationID)
	exec("UPDATE atlas_auth.users SET status='inactive' WHERE id=3; UPDATE atlas_auth.users SET status='active' WHERE id=3")
	jobs, err = Pending(ctx, worker)
	if err != nil || len(jobs) != 1 || !jobs[0].Urgent {
		t.Fatal(jobs, err)
	}
	process(jobs[0].OperationID)
	check("SELECT state='confirmed' FROM atlas_auth.external_effects WHERE kind='database_suspension'")
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(3,1)")
	admin = actor(2, "u2")
	employee = actor(3, "u3")
	latest := func() Status {
		t.Helper()
		r, err := Read(ctx, db, employee, 0)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	reenable := func(key string) Redemption {
		t.Helper()
		r := request(admin, Change{UserID: 3, Version: latest().Version, Action: "reenable", Group: reader, Key: key}, nil)
		process(r.OperationID)
		return Redemption{Key: key, Action: "setup", OperationID: r.OperationID, Version: r.Version}
	}
	interrupted := reenable("interrupted")
	_, err = Redeem(ctx, worker, employee, interrupted, "canary", func(context.Context, dbtarget.Request) (dbtarget.Observation, error) {
		return dbtarget.Observation{}, errors.New("canary")
	})
	if err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatal(err)
	}
	redeem(employee, interrupted, ErrConflict)
	if state := latest(); state.Desired != "disabled" || state.State != "pending" {
		t.Fatal(state)
	}
	process(latest().OperationID)
	// A known pre-change refusal consumes this submission, not the manager's
	// remaining approval window. Never replay its key, ID or verifier.
	refuse := func(key string) Redemption {
		t.Helper()
		r := reenable(key)
		_, err := Redeem(ctx, worker, employee, r, "canary", func(context.Context, dbtarget.Request) (dbtarget.Observation, error) {
			return dbtarget.Observation{}, dbtarget.ErrSetupBlocked
		})
		if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		return r
	}
	expired := refuse("expire-after-refusal")
	expireSetup(expired.OperationID)
	blockedSetup := latest()
	redeem(employee, Redemption{Action: "setup", Version: blockedSetup.Version, OperationID: blockedSetup.OperationID, Key: "after-expiry"}, ErrConflict)
	stopExpired := request(admin, Change{UserID: 3, Version: blockedSetup.Version, Action: "disable", Key: "disable-expired"}, nil)
	process(stopExpired.OperationID)
	refused := refuse("again")
	failed := latest()
	if failed.State != "failed" || failed.Desired != "enabled" || failed.Version != refused.Version+1 {
		t.Fatal("refused setup triggered containment", failed)
	}
	check("SELECT EXISTS(SELECT FROM audit.iam_events WHERE outcome='failed' AND reason_code='rejected' AND correlation_id=$1::text::uuid)", failed.OperationID)
	due()
	before = calls
	process(failed.OperationID)
	if calls != before || latest().OperationID != failed.OperationID || latest().State != "failed" || latest().Observed != "disabled" {
		t.Fatal("inspection replayed or superseded refused setup", latest())
	}
	redeem(employee, refused, ErrConflict)
	fresh := Redemption{Action: "setup", Version: failed.Version, OperationID: failed.OperationID, Key: refused.Key}
	redeem(employee, fresh, ErrConflict)
	fresh.Key = "fresh"
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3); DELETE FROM atlas_auth.user_roles WHERE user_id=2")
	redeem(employee, fresh, ErrConflict)
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(2,3); DELETE FROM atlas_auth.user_roles WHERE user_id=1")
	active := redeem(employee, fresh, nil)
	redeem(employee, fresh, ErrConflict)
	due()
	err = Process(ctx, worker, active.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		return dbtarget.Observation{Login: active.Login, Group: reader, Generation: r.Generation, Enabled: true, Drift: true}, nil
	})
	if err == nil || latest().Desired != "disabled" {
		t.Fatal("drift did not trigger containment")
	}
	// Serialize a second account command behind the in-flight disable.
	hold := latest()
	started, resume, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- Process(ctx, worker, hold.OperationID, func(ctx context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
			if r.Action == "inspect" {
				return run(ctx, r)
			}
			close(started)
			select {
			case <-ctx.Done():
				return dbtarget.Observation{}, ctx.Err()
			case <-resume:
			}
			return run(ctx, r)
		})
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check("SELECT NOT pg_try_advisory_xact_lock(28006,hashint8(3)) AND NOT pg_try_advisory_xact_lock(28004)")
	// Re-enabling can succeed only after the disable confirms termination.
	second := Change{UserID: 3, Version: hold.Version, Action: "reenable", Key: "none"}
	admitted := make(chan error, 1)
	go func() {
		_, err := Request(ctx, db, admin, second)
		admitted <- err
	}()
	blocked, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	for {
		select {
		case err := <-admitted:
			t.Fatalf("reenable returned before disable completed: %v", err)
		default:
		}
		var waiting bool
		if err := owner.QueryRow(blocked, `SELECT EXISTS(SELECT FROM pg_locks
			WHERE locktype='advisory' AND classid=28006 AND objid=hashint8(3)::oid
			AND objsubid=2 AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatalf("reenable did not wait on the account lock: %v", err)
		}
		if waiting {
			break
		}
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-admitted; err != nil {
		t.Fatal(err)
	}
	check(`SELECT state='applied' AND terminated AND NOT current_intent
		FROM atlas_auth.database_operations WHERE operation_id=$1::text::uuid`, hold.OperationID)
	process(hold.OperationID)
	next := func(action, key, group string) Redemption {
		t.Helper()
		r := request(admin, Change{UserID: 3, Version: latest().Version, Action: action, Group: group, Key: key}, nil)
		process(r.OperationID)
		return Redemption{Key: key, Action: "setup", OperationID: r.OperationID, Version: r.Version}
	}
	reenabled := latest()
	if reenabled.Version != hold.Version+1 || reenabled.State != "pending" || reenabled.Desired != "setup" {
		t.Fatalf("unexpected state after disable and reenable: %+v", reenabled)
	}
	process(reenabled.OperationID)
	none := Redemption{Key: second.Key, Action: "setup", OperationID: reenabled.OperationID, Version: reenabled.Version}
	redeem(employee, none, ErrConflict)
	if latest().Version != none.Version {
		t.Fatal("consumed setup without group")
	}
	redeem(employee, next("assign", "reader", reader), nil)
	none = next("assign", "downgrade", "")
	redeem(employee, none, ErrConflict)
	readerSetup := next("assign", "restore", reader)
	redeem(employee, none, ErrConflict)
	redeem(employee, readerSetup, nil)
	// A denied first create has no approved predecessor. The absent login
	// must not be reported as drift or scheduled for containment.
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3)")
	first := request(admin, Change{UserID: 1, Action: "create", Group: reader, Key: "denied-first"}, nil)
	exec("DELETE FROM atlas_auth.user_roles WHERE user_id=2")
	if err := Process(ctx, worker, first.OperationID, func(context.Context, dbtarget.Request) (dbtarget.Observation, error) {
		t.Fatal("target contacted on first denial")
		return dbtarget.Observation{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE atlas_auth.database_operations SET next_check=clock_timestamp() WHERE current_intent AND user_id=1")
	if err := Process(ctx, worker, first.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
		if r.Action != "inspect" {
			t.Fatal("replayed denied create")
		}
		return dbtarget.Observation{Terminated: true}, nil
	}); err != nil {
		t.Fatal(err)
	}
	check("SELECT state='denied' AND NOT drift AND observed='missing' FROM atlas_auth.database_operations WHERE current_intent AND user_id=1")
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(2,3)")
	// Rehearse the operator hold on an isolated snapshot containing a valid
	// setup. Disable every restored intent before opening dispatch or ingress.
	saved := next("reset", "before-restore", "")
	owner.Close()
	db.Close()
	worker.Close()
	if err := c.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	owner, db, worker = pool(""), pool("atlas_iam"), pool("atlas_iam_worker")
	next("disable", "after-snapshot", "")
	owner.Close()
	db.Close()
	worker.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	owner, db, worker = pool(""), pool("atlas_iam"), pool("atlas_iam_worker")
	if latest().OperationID != saved.OperationID {
		t.Fatal("unexpected snapshot")
	}
	exec("SELECT atlas_auth.hold_restored(user_id,operation_id) FROM atlas_auth.database_operations WHERE current_intent")
	redeem(employee, saved, ErrConflict)
	restored, err := Pending(ctx, worker)
	if err != nil || len(restored) != 2 {
		t.Fatal(restored, err)
	}
	for _, j := range restored {
		if !j.Urgent {
			t.Fatal("grant after restore")
		}
		if err := Process(ctx, worker, j.OperationID, func(_ context.Context, r dbtarget.Request) (dbtarget.Observation, error) {
			if r.Action == "inspect" {
				return dbtarget.Observation{}, nil
			}
			if r.Action != "disable" {
				t.Fatal("unexpected restored operation")
			}
			return dbtarget.Observation{OperationID: r.OperationID, Stage: "applied", Generation: r.Generation, Terminated: true}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check("SELECT bool_and(desired='disabled' AND terminated AND NOT drift) FROM atlas_auth.database_operations WHERE current_intent")
	check("SELECT NOT EXISTS (SELECT FROM audit.iam_events e WHERE e::text LIKE '%canary%')")
	check("SELECT NOT EXISTS (SELECT FROM atlas_auth.database_operations e WHERE e::text LIKE '%canary%')")
}

func TestExpiredObservation(t *testing.T) {
	// When reference is offline, River itself is unavailable and cannot record
	// an inspection failure. A past successful termination is historical only.
	o := operation{UserID: 1, Generation: 2, Desired: "disabled", State: "applied", Observed: "disabled", Terminated: true, NextCheck: time.Now().Add(time.Minute)}
	if got := status(o); got.Observed != "disabled" || !got.Terminated {
		t.Fatal(got)
	}
	o.NextCheck = time.Now().Add(-time.Minute)
	if got := status(o); got.Observed != "unknown" || got.Terminated || got.State != "applied" || got.Desired != "disabled" {
		t.Fatal(got)
	}
}
