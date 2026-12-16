package provision

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/provision/provisiondb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestApprovalReference(t *testing.T) {
	for _, raw := range []string{"https://invite/secret", "secret:credential", "IAM-7/foo", ""} {
		if approvalReference.MatchString(raw) {
			t.Errorf("allowed non-ticket reference %q", raw)
		}
	}
	if !approvalReference.MatchString("IAM-7") {
		t.Fatal("rejected ticket reference")
	}
}

func TestIdentityProvisioning(t *testing.T) {
	t.Run("fresh recovery", func(t *testing.T) { testProvisioning(t, Bootstrap) })
	t.Run("existing sealed bootstrap", func(t *testing.T) { testProvisioning(t, Adopt) })
	testProvisioning(t, Link)
}

func testProvisioning(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := container.Terminate(cleanup); err != nil {
			t.Error(err)
		}
	})
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if scenario == Adopt {
		prepareAdoption(t, db)
	}
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}

	// Run provisioning as the documented host role, never as the fixture owner.
	_, err = db.Exec(ctx, `
CREATE ROLE operator_fixture;
GRANT USAGE ON SCHEMA atlas_auth, audit TO operator_fixture;
GRANT SELECT, INSERT ON atlas_auth.users, atlas_auth.external_identities,
    atlas_auth.bootstrap TO operator_fixture;
GRANT SELECT ON atlas_auth.reference_roles, atlas_auth.phase3_links, atlas_auth.recovery_seal TO operator_fixture;
GRANT SELECT ON atlas_auth.permissions, atlas_auth.roles, atlas_auth.role_permissions,
    atlas_auth.effective_permissions, atlas_auth.seed_permissions, atlas_auth.seed_assignments TO operator_fixture;
GRANT SELECT, INSERT ON atlas_auth.user_roles, atlas_auth.policy_activation TO operator_fixture;

GRANT UPDATE(retired_at) ON atlas_auth.external_identities TO operator_fixture;
GRANT INSERT ON audit.iam_events TO operator_fixture;`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["role"] = "operator_fixture"
	operator, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer operator.Close()
	var role string
	if err := operator.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil || role != "operator_fixture" {
		t.Fatalf("unexpected database role %s: %v", role, err)
	}

	const issuer = "https://fixture.example.org"
	proof := func(subject string) identity.Subject {
		return identity.Subject{Issuer: issuer, Subject: subject, AuthenticatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)}
	}
	assertState := func(query string, args ...any) {
		t.Helper()
		var ok bool
		if err := db.QueryRow(ctx, query, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("unexpected state: %v (%s)", err, query)
		}
	}
	deny := func(req Request, pair identity.Subject) {
		t.Helper()
		if id, err := Apply(ctx, operator, req, pair); !errors.Is(err, ErrDenied) || id != 0 {
			t.Fatalf("expected refusal, got %d %v", id, err)
		}
	}
	apply := func(req Request) int64 {
		t.Helper()
		id, err := Apply(ctx, operator, req, proof(req.Subject))
		if err != nil || id < 1 {
			t.Fatalf("apply %s: %d %v", req.Action, id, err)
		}
		return id
	}

	if scenario == Bootstrap {
		boot := Request{Action: Bootstrap, Issuer: issuer, Subject: "first", Approval: "IAM-3", Name: "Fixture", Email: "fixture@example.org"}
		admin := apply(boot)
		t.Run("custom administrator closes recovery", func(t *testing.T) {
			tx, err := db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			_, err = tx.Exec(ctx, `INSERT INTO atlas_auth.roles(name) VALUES('custom administrator');
			INSERT INTO atlas_auth.role_permissions(role_id,permission) SELECT r.id,p.name FROM atlas_auth.roles r,atlas_auth.permissions p WHERE r.name='custom administrator' AND p.administrative;
			INSERT INTO atlas_auth.users(name,email,status) VALUES ('custom','custom@example.org','active');
			INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'issuer','custom' FROM atlas_auth.users WHERE name='custom';
			INSERT INTO atlas_auth.user_roles SELECT u.id,r.id FROM atlas_auth.users u,atlas_auth.roles r WHERE u.name='custom' AND r.name='custom administrator';
			SET CONSTRAINTS ALL IMMEDIATE;
			DELETE FROM atlas_auth.user_roles WHERE user_id=(SELECT id FROM atlas_auth.users WHERE name='custom');
			SET LOCAL ROLE operator_fixture`)
			if err != nil {
				t.Fatal(err)
			}
			ok, err := provisiondb.New(tx).InitialRecovery(ctx)
			if err != nil || !ok.Valid || ok.Bool {
				t.Fatalf("custom admin revocation reopened initial recovery: %v %v", ok, err)
			}
		})
		second := Request{Action: "recovery_admin", Issuer: issuer, Subject: "second", Approval: "IAM-4", Name: "Recovery", Email: "recovery@example.org", ApproverID: admin}
		deny(second, proof("second"))
		second.Approver = proof("first")
		deny(second, proof("first"))
		self := second
		self.Subject = "first"
		deny(self, proof("first"))
		recovery := apply(second)
		deny(second, proof("second"))
		second.Subject = "third"
		deny(second, proof("third"))
		if _, err := db.Exec(ctx, "DELETE FROM atlas_auth.user_roles WHERE user_id=$1", recovery); err != nil {
			t.Fatal(err)
		}
		deny(second, proof("third"))
		assertState(`SELECT (SELECT count(*) FROM atlas_auth.users)=2
            AND (SELECT count(*) FROM atlas_auth.user_roles)=1
            AND (SELECT count(*) FROM atlas_auth.seed_assignments)=2
            AND NOT EXISTS(SELECT FROM atlas_auth.reference_roles)
            AND (SELECT count(*) FROM audit.iam_events WHERE action='recovery_admin' AND outcome='success' AND actor_id=$1)=1
            AND (SELECT count(*) FROM audit.iam_events WHERE action='recovery_admin' AND outcome='denied')=6`, admin)
		return
	}
	if scenario == Adopt {
		checkAdoption(t, db, operator, proof("legacy-admin"))
		return
	}

	// IAM-3-B04. No partial employee, link, grant or seal on refusal.
	boot := Request{Action: Bootstrap, Issuer: issuer, Subject: "first", Approval: "IAM-3", Name: "Fixture", Email: "fixture@example.org"}
	t.Run("canceled lock wait records failure", func(t *testing.T) {
		holder, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Rollback(ctx) }()
		if _, err := holder.Exec(ctx, "SELECT pg_advisory_xact_lock(28004)"); err != nil {
			t.Fatal(err)
		}
		blocked, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		result := make(chan error, 1)
		go func() { _, err := Apply(blocked, operator, boot, proof("first")); result <- err }()
		for {
			var waiting bool
			if err := holder.QueryRow(blocked, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND objid=28004 AND NOT granted)`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		if err := <-result; err == nil {
			t.Fatal("interrupted bootstrap succeeded")
		}
		var count int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM audit.iam_events WHERE action='bootstrap' AND outcome='failed'").Scan(&count); err != nil || count != 1 {
			t.Errorf("interruption audit count %d: %v", count, err)
		}
	})
	deny(boot, identity.Subject{})
	deny(boot, proof("not-first"))
	missing := boot
	missing.Approval = ""
	deny(missing, proof("first"))
	missing = boot
	missing.Name = ""
	deny(missing, proof("first"))
	assertState(`SELECT NOT EXISTS(TABLE atlas_auth.users) AND NOT EXISTS(TABLE atlas_auth.external_identities)
        AND NOT EXISTS(TABLE atlas_auth.reference_roles) AND NOT EXISTS(TABLE atlas_auth.bootstrap)`)

	// Preserve pre-transition evidence before activation freezes legacy grants.
	if _, err := db.Exec(ctx, `INSERT INTO atlas_auth.reference_roles (issuer,subject,role,granted_by)
        VALUES ($1,'first','admin','legacy'),($1,'second','admin','legacy'),
        ($1,'viewer','viewer','legacy'),($1,'viewer','operator','legacy'),
        ($1,'maintainer','maintainer','legacy'),($1,'operator','operator','legacy'),
        ($1,'inactive','admin','legacy'),($1,'recovery','admin','legacy')`, issuer); err != nil {
		t.Fatal(err)
	}

	// IAM-3-B01/B02. Contenders include different designated subjects.
	type result struct {
		id      int64
		subject string
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, subject := range []string{"first", "second"} {
		req := boot
		req.Subject = subject
		go func() {
			<-start
			id, err := Apply(ctx, operator, req, proof(req.Subject))
			results <- result{id, req.Subject, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || a.id < 1 || !errors.Is(b.err, ErrDenied) {
		t.Fatalf("bootstrap results: %+v, %+v", a, b)
	}
	boot.Subject = a.subject
	deny(boot, proof(a.subject))
	assertState(`SELECT (SELECT count(*) FROM atlas_auth.users)=1
        AND (SELECT count(*) FROM atlas_auth.external_identities)=1
        AND (SELECT count(*) FROM atlas_auth.reference_roles)=8
        AND EXISTS(SELECT FROM atlas_auth.policy_activation)
        AND (SELECT count(*) FROM atlas_auth.user_roles)=1
        AND EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=$1 AND role_id=3)
        AND EXISTS(SELECT FROM atlas_auth.bootstrap WHERE user_id=$1)
        AND EXISTS(SELECT FROM atlas_auth.reference_roles WHERE subject=$2 AND role='admin')
        AND (SELECT count(*) FROM audit.iam_events WHERE action='bootstrap' AND outcome='success')=1
        AND (SELECT count(*) FROM audit.iam_events WHERE action='bootstrap' AND outcome='denied')=6`, a.id, a.subject)

	assertState(`SELECT count(*)=6 FROM audit.iam_events WHERE correlation_id =
        (SELECT correlation_id FROM audit.iam_events WHERE action='bootstrap' AND outcome='success')`)
	unsafe := boot
	unsafe.Approval = "https://invite/secret"
	deny(unsafe, proof(a.subject))
	assertState(`SELECT NOT EXISTS(SELECT FROM audit.iam_events WHERE safe_changes::text LIKE '%invite%')`)

	// IAM-3-L03/L04. A different verified pair with the same contact details
	// cannot be folded into the existing employee by inference.
	recoveryBypass := Request{Action: "recovery_admin", Issuer: issuer, Subject: "new", Approval: "IAM-4", Name: "Recovery", Email: "recovery@example.org", ApproverID: a.id, Approver: proof(a.subject)}
	deny(recoveryBypass, proof("new"))
	link := boot
	link.Action, link.Subject = Link, "viewer"
	deny(link, proof("viewer"))
	link.ApproverID, link.Approver = a.id, proof(a.subject)
	expired := proof("viewer")
	expired.AuthenticatedAt = time.Now().Add(-5 * time.Minute)
	deny(link, expired)
	expiredSession := proof("viewer")
	expiredSession.ExpiresAt = time.Now()
	deny(link, expiredSession)
	staleApproval := link
	staleApproval.Approver.AuthenticatedAt = expired.AuthenticatedAt
	deny(staleApproval, proof("viewer"))
	staleApproval.Approver = proof(a.subject)
	staleApproval.Approver.ExpiresAt = time.Now()
	deny(staleApproval, proof("viewer"))
	assertState("SELECT count(*)=1 FROM atlas_auth.users")
	// IAM-4-T03. A legacy viewer/operator receives no implicit grant.
	for _, role := range []string{"admin", "maintainer", "*"} {
		invalid := link
		invalid.SeedRole = role
		deny(invalid, proof("viewer"))
	}
	viewer := apply(link)
	assertState("SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=$1)", viewer)
	if viewer == a.id || apply(link) != viewer {
		t.Fatal("mapping not stable and distinct")
	}
	assertState(`SELECT (SELECT count(*) FROM atlas_auth.external_identities WHERE user_id=$1)=1
        AND (SELECT count(*) FROM atlas_auth.reference_roles WHERE subject='viewer' AND granted_by='legacy')=2`, viewer)
	collision := link
	collision.UserID = a.id
	deny(collision, proof("viewer"))
	link.Subject = "unknown"
	deny(link, proof("unknown"))
	assertState("SELECT count(*)=2 FROM atlas_auth.users")

	// IAM-3-L01/L02. The recovery administrator must be provisioned before
	// retiring the first administrator's pair. A proof for another pair or
	// another actor, or the target approving their own link, is insufficient.
	link.Subject = "recovery"
	link.SeedRole = "admin"
	recovery := apply(link)
	if apply(link) != recovery {
		t.Fatal("repeated approval changed employee")
	}
	assertState(`SELECT count(*) FILTER (WHERE action='link' AND outcome='success'
		AND safe_changes->>'role_id'='3' AND safe_changes->>'assigned'='true')=1
		AND count(*) FILTER (WHERE action='link' AND outcome='unchanged'
		AND safe_changes->>'role_id'='3' AND safe_changes->>'assigned'='false')=1
		AND count(*) FILTER (WHERE action='user_roles.insert')=1
		FROM audit.iam_events WHERE target_id=$1::bigint::text`, recovery)
	assertState("SELECT atlas_auth.full_admin($1)", recovery)
	link.SeedRole = ""
	move := Request{Action: Migrate, Issuer: issuer, Subject: "replacement", PreviousIssuer: issuer, PreviousSubject: a.subject, UserID: a.id, Approval: "IAM-4", ApproverID: a.id, Approver: proof(a.subject)}
	deny(move, proof(move.Subject))
	move.ApproverID = recovery
	deny(move, proof(move.Subject))
	move.Approver = proof("recovery")
	deny(move, proof("viewer"))
	collision = move
	collision.Subject = "viewer"
	deny(collision, proof("viewer"))
	// An attempted move from a different employee must roll back the newly
	// staged pair without disturbing the original grants, while preserving the refusal audit.
	wrongOwner := move
	wrongOwner.PreviousSubject = "viewer"
	var denied int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM audit.iam_events WHERE action='migrate' AND outcome='denied'").Scan(&denied); err != nil {
		t.Fatal(err)
	}
	deny(wrongOwner, proof(wrongOwner.Subject))
	assertState(`SELECT (SELECT count(*) FROM atlas_auth.external_identities WHERE user_id=$1 AND retired_at IS NULL)=1
        AND NOT EXISTS(SELECT FROM atlas_auth.external_identities WHERE subject='replacement')
        AND NOT EXISTS(SELECT FROM atlas_auth.reference_roles WHERE subject='replacement')
        AND (SELECT count(*) FROM audit.iam_events WHERE action='migrate' AND outcome='denied')=$2`, a.id, denied+1)
	stale := proof(move.Subject)
	if apply(move) != a.id {
		t.Fatal("migration changed employee")
	}
	assertState(`SELECT EXISTS(SELECT FROM atlas_auth.external_identities WHERE user_id=$1 AND subject=$2 AND retired_at IS NOT NULL)
        AND EXISTS(SELECT FROM atlas_auth.external_identities WHERE user_id=$1 AND subject='replacement' AND retired_at IS NULL)
        AND EXISTS(SELECT FROM atlas_auth.users WHERE id=$1 AND authentication_cutoff IS NOT NULL)
        AND NOT EXISTS(SELECT FROM atlas_auth.reference_roles WHERE subject='replacement')
        AND EXISTS(SELECT FROM atlas_auth.reference_roles WHERE subject=$2 AND role='admin')
        AND atlas_auth.full_admin($1)`, a.id, a.subject)
	link.Subject = a.subject
	link.ApproverID, link.Approver = recovery, proof("recovery")
	deny(link, proof(a.subject))
	link.Subject = "viewer"
	link.UserID = recovery
	link.ApproverID, link.Approver = a.id, proof("replacement")
	deny(link, proof("viewer"))
	// Neither a pre-cutoff session for the new pair nor an ordinary
	// non-admin pair can approve a new mapping.
	link.UserID = 0
	link.Approver = stale
	deny(link, proof("viewer"))
	link.ApproverID, link.Approver = viewer, proof("viewer")
	link.Subject = "recovery"
	deny(link, proof("recovery"))
	assertState("SELECT count(*)=3 FROM atlas_auth.users")
	assertState(`SELECT NOT EXISTS (SELECT FROM audit.iam_events WHERE safe_changes::text LIKE '%fixture@example.org%')`)

	// IAM-4-T01..T06. Only the reviewed seed is copied. A linked person
	// may be explicitly approved for general use after initial denial.
	approved := Request{
		Action: Link, Issuer: issuer, Subject: "maintainer", Name: "Test", Email: "test@example.org",
		Approval: "IAM-44", ApproverID: recovery, Approver: proof("recovery"), SeedRole: "maintainer",
	}
	maintainer := apply(approved)
	assertState("SELECT count(*)=1 AND min(role_id)=2 FROM atlas_auth.user_roles WHERE user_id=$1", maintainer)
	approved.Subject, approved.UserID, approved.SeedRole = "viewer", viewer, "standard"
	apply(approved)
	assertState("SELECT count(*)=1 AND min(role_id)=1 FROM atlas_auth.user_roles WHERE user_id=$1", viewer)
	approved.Subject, approved.UserID, approved.SeedRole = "operator", 0, ""
	opID := apply(approved)
	assertState("SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=$1)", opID)
	approved.Subject, approved.SeedRole = "inactive", "admin"
	inactive := apply(approved)
	if _, err := db.Exec(ctx, "UPDATE atlas_auth.users SET status='inactive' WHERE id=$1", inactive); err != nil {
		t.Fatal(err)
	}
	deny(approved, proof("inactive"))
	if _, err := db.Exec(ctx, "DELETE FROM atlas_auth.reference_roles WHERE subject='inactive'"); err == nil {
		t.Fatal("legacy roles remained mutable")
	}
	t.Run("migration review", func(t *testing.T) {
		checkComparison(t, operator, recovery, maintainer, viewer, opID, inactive, a.id, issuer, a.subject)
	})
	// A host retry may reuse a live assignment, never reinstate a revoked
	// one. Direct permission changes cannot turn a seed into an escalation.
	approved.Subject, approved.UserID, approved.SeedRole = "viewer", viewer, "standard"
	if _, err := db.Exec(ctx, "DELETE FROM atlas_auth.user_roles WHERE user_id=$1", viewer); err != nil {
		t.Fatal(err)
	}
	deny(approved, proof("viewer"))
	assertState("SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=$1)", viewer)
	if _, err := db.Exec(ctx, "DELETE FROM atlas_auth.seed_assignments WHERE user_id=$1", viewer); err == nil {
		t.Fatal("erased assignment history")
	}
	if _, err := db.Exec(ctx, "TRUNCATE atlas_auth.seed_permissions"); err == nil {
		t.Fatal("erased original permission matrix")
	}
	if _, err := db.Exec(ctx, "INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES (1,'manage_roles')"); err != nil {
		t.Fatal(err)
	}
	approved.Subject, approved.UserID = "operator", opID
	deny(approved, proof("operator"))
	assertState("SELECT NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=$1)", opID)
	if _, err := db.Exec(ctx, "UPDATE atlas_auth.users SET authentication_cutoff='infinity' WHERE id=$1", opID); err != nil {
		t.Fatal(err)
	}
	approved.SeedRole = ""
	deny(approved, proof("operator"))
	// A revoked legacy admin cannot authorize mappings.
	if _, err := db.Exec(ctx, "DELETE FROM atlas_auth.user_roles WHERE user_id=$1", a.id); err != nil {
		t.Fatal(err)
	}
	approved.Subject, approved.UserID, approved.SeedRole = "viewer", viewer, ""
	approved.ApproverID, approved.Approver = a.id, proof("replacement")
	deny(approved, proof("viewer"))

	for _, boundary := range []string{"rollback-timeout", "commit-canceled", "commit-unknown"} {
		t.Run(boundary, func(t *testing.T) {
			op, stop := context.WithCancel(ctx)
			defer stop()
			config := cfg.Copy()
			config.ConnConfig.Tracer = boundaryTrace{boundary, stop}
			pool, err := pgxpool.NewWithConfig(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			req := Request{Action: Link, Issuer: issuer, Subject: "viewer", UserID: viewer, Approval: boundary, ApproverID: recovery, Approver: proof("recovery")}
			target := proof(req.Subject)
			if boundary == "rollback-timeout" {
				target = identity.Subject{}
			}
			id, err := Apply(op, pool, req, target)
			if id != 0 || err == nil {
				t.Fatalf("expected interruption, got %d %v", id, err)
			}
			var denied, failed, succeeded int
			if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome='denied'),
                count(*) FILTER (WHERE outcome='failed'), count(*) FILTER (WHERE outcome='success')
                FROM audit.iam_events WHERE safe_changes->>'approval'=$1`, boundary).Scan(&denied, &failed, &succeeded); err != nil {
				t.Fatal(err)
			}
			switch boundary {
			case "rollback-timeout":
				if !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "rollback") || denied != 1 {
					t.Errorf("denials %d, rollback error: %v", denied, err)
				}
			case "commit-canceled":
				if failed != 1 || succeeded != 0 {
					t.Errorf("failed %d, succeeded %d: %v", failed, succeeded, err)
				}
			case "commit-unknown":
				if !strings.Contains(err.Error(), "reconcile before retry") || failed != 0 || denied != 0 {
					t.Errorf("uncertain outcome recorded %d failures, %d denials: %v", failed, denied, err)
				}
			}
		})
	}
}

// Interrupt a real transaction after the final proof check or during cleanup.
type boundaryTrace struct {
	mode   string
	cancel context.CancelFunc
}

func (b boundaryTrace) TraceQueryStart(ctx context.Context, conn *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	switch {
	case q.SQL == "rollback" && b.mode == "rollback-timeout":
		<-ctx.Done()
	case q.SQL == "commit" && b.mode == "commit-canceled":
		b.cancel()
	case q.SQL == "commit" && b.mode == "commit-unknown":
		// Allow the write but prevent the client from reading the response.
		if err := conn.PgConn().Conn().SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
			panic(err)
		}
	}
	return ctx
}

func (boundaryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Commit the Phase 3 data before applying the policy migrations.
func prepareAdoption(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	ctx := t.Context()
	sqlDB := stdlib.OpenDBFromPool(db)
	defer func() { _ = sqlDB.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("../migrations/atlas"), goose.WithTableName("atlas_goose_version"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
		INSERT INTO atlas_auth.users(name,email,status) VALUES
		  ('legacy-admin','a@example.org','active'), ('linked','b@example.org','active'),
		  ('unlinked','c@example.org','active'), ('inactive','d@example.org','inactive'),
		  ('viewer','e@example.org','active'), ('operator','f@example.org','active'),
		  ('maintainer','g@example.org','active'), ('admin','h@example.org','active');
		INSERT INTO atlas_auth.bootstrap(user_id) SELECT id FROM atlas_auth.users WHERE name='legacy-admin';
		INSERT INTO atlas_auth.external_identities(user_id,issuer,subject)
		  SELECT id,'https://fixture.example.org',name FROM atlas_auth.users WHERE name <> 'unlinked';
		INSERT INTO atlas_auth.reference_roles(issuer,subject,role,granted_by)
		  SELECT 'https://fixture.example.org', name,
		    CASE WHEN name IN ('operator','maintainer','admin') THEN name ELSE 'viewer' END, 'legacy'
		  FROM atlas_auth.users WHERE name <> 'legacy-admin'`); err != nil {
		t.Fatal(err)
	}
}

func checkAdoption(t *testing.T, db, operator *pgxpool.Pool, who identity.Subject) {
	t.Helper()
	ctx := t.Context()
	var id int64
	var sealed time.Time
	if err := db.QueryRow(ctx, "SELECT user_id, sealed_at FROM atlas_auth.bootstrap").Scan(&id, &sealed); err != nil {
		t.Fatal(err)
	}
	req := Request{Action: Adopt, Approval: "IAM-4", UserID: id, Subject: who.Subject, Issuer: who.Issuer}
	if _, err := Apply(ctx, operator, req, who); !errors.Is(err, ErrDenied) {
		t.Fatalf("adoption without admin grant: %v", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO atlas_auth.reference_roles(issuer,subject,role,granted_by)
       VALUES ($1,$2,'admin','legacy')`, who.Issuer, who.Subject); err != nil {
		t.Fatal(err)
	}
	if got, err := Apply(ctx, operator, req, who); err != nil || got != id {
		t.Fatalf("adopt %d: %v", got, err)
	}
	if _, err := Apply(ctx, operator, req, who); !errors.Is(err, ErrDenied) {
		t.Fatalf("repeat adoption: %v", err)
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT atlas_auth.full_admin($1) AND EXISTS(TABLE atlas_auth.policy_activation)
		AND EXISTS(SELECT FROM atlas_auth.bootstrap WHERE user_id=$1 AND sealed_at=$2)
		AND (SELECT count(*) FROM audit.iam_events WHERE action='adopt' AND outcome='success' AND target_id=$1::bigint::text)=1`,
		id, sealed).Scan(&ok); err != nil || !ok {
		t.Fatalf("committed adoption: %v", err)
	}

	// All three viewers now have identical access. Only one could use it before.
	if _, err := db.Exec(ctx, `
		INSERT INTO atlas_auth.external_identities(user_id,issuer,subject)
		  SELECT id,'https://fixture.example.org',name FROM atlas_auth.users WHERE name='unlinked';
		UPDATE atlas_auth.users SET status='active' WHERE name='inactive';
		INSERT INTO atlas_auth.roles(name) VALUES ('viewer only');
		INSERT INTO atlas_auth.role_permissions SELECT id,'view_reference' FROM atlas_auth.roles WHERE name='viewer only';
		INSERT INTO atlas_auth.user_roles SELECT u.id,r.id FROM atlas_auth.users u, atlas_auth.roles r
		  WHERE u.name IN ('linked','unlinked','inactive') AND r.name='viewer only'`); err != nil {
		t.Fatal(err)
	}
	query, err := os.ReadFile("compare.sql")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := operator.Query(ctx, string(query))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	// Linked employees left without an assignment lose the full legacy set.
	operates := []string{"cancel_loads", "check_sources", "submit_loads", "view_reference"}
	maintains := append(slices.Clone(operates), "edit_sources", "import_sources", "inspect_sources")
	losses := map[string][]string{
		"viewer": {"view_reference"}, "operator": operates,
		"maintainer": maintains, "admin": append(slices.Clone(maintains), "manage_registry"),
	}
	seen := 0
	for rows.Next() {
		var employee int64
		var ref, state string
		var missing, expanded, legacy []string
		var review bool
		if err := rows.Scan(&employee, &ref, &state, &missing, &expanded, &review, &legacy); err != nil {
			t.Fatal(err)
		}
		if employee == id {
			continue
		}
		seen++
		var name string
		if err := db.QueryRow(ctx, "SELECT name FROM atlas_auth.users WHERE id=$1", employee).Scan(&name); err != nil {
			t.Fatal(err)
		}
		role := "viewer"
		lost, prior := losses[name]
		if prior {
			role = name
			slices.Sort(lost)
		}
		var gained []string
		if name == "inactive" || name == "unlinked" {
			gained = []string{"view_reference"}
		}
		if !slices.Equal(legacy, []string{role}) || !slices.Equal(missing, lost) || !slices.Equal(expanded, gained) || review != (name != "linked") {
			t.Errorf("%s: legacy %v missing %v expanded %v review %v", name, legacy, missing, expanded, review)
		}
	}
	if rows.Err() != nil || seen != 7 {
		t.Fatalf("comparisons: %d, %v", seen, rows.Err())
	}
}

func checkComparison(t *testing.T, db *pgxpool.Pool, admin, maintainer, viewer, operator, inactive, migrated int64, issuer, oldSubject string) {
	t.Helper()
	query, err := os.ReadFile("compare.sql")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(t.Context(), string(query))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[int64]bool{}
	pairRef := func(subject string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("[%q, %q]", issuer, subject))))
	}
	pairs := map[string]string{pairRef(oldSubject): "retired", pairRef("replacement"): "new"}
	for rows.Next() {
		var id int64
		var pair, state string
		var missing, expanded, legacy []string
		var blocked bool
		if err := rows.Scan(&id, &pair, &state, &missing, &expanded, &blocked, &legacy); err != nil {
			t.Fatal(err)
		}
		if len(pair) != 64 || !blocked {
			t.Fatalf("unreviewed delta or unsafe key %q %v", pair, blocked)
		}
		seen[id] = true
		switch id {
		case migrated:
			if expected, ok := pairs[pair]; !ok || expected != state {
				t.Fatalf("unexpected migrated pair %q (%s)", pair, state)
			}
			delete(pairs, pair)
			if state == "retired" && (len(expanded) > 0 || len(missing) != 0 || !slices.Contains(legacy, "admin")) || state == "new" && (len(missing) > 0 || !slices.Contains(expanded, "manage_registry")) {
				t.Fatalf("migration delta %s %v %v", state, missing, expanded)
			}
		case admin:
			if len(missing) != 0 || !slices.Contains(expanded, "manage_employees") {
				t.Errorf("admin delta %v %v", missing, expanded)
			}
		case maintainer:
			if len(missing) != 0 || !slices.Contains(expanded, "use_application") || slices.Contains(expanded, "manage_employees") {
				t.Errorf("maintainer delta %v %v", missing, expanded)
			}
		case viewer:
			if len(missing) != 0 || !slices.Contains(legacy, "viewer") || !slices.Contains(expanded, "view_profile") {
				t.Errorf("viewer delta %v %v", missing, expanded)
			}
		case operator:
			if len(missing) != 0 || !slices.Contains(legacy, "operator") || len(expanded) != 0 {
				t.Errorf("operator delta %v %v", missing, expanded)
			}
		case inactive:
			if state != "inactive" || len(expanded) != 0 {
				t.Errorf("inactive state %s %v", state, expanded)
			}
		case 0:
			if state != "unmapped" {
				t.Errorf("unmapped state %s", state)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 0 {
		t.Fatalf("missing migration pairs: %v", pairs)
	}
	for _, id := range []int64{0, admin, maintainer, viewer, operator, inactive} {
		if !seen[id] {
			t.Errorf("missing review for employee %d", id)
		}
	}
}
