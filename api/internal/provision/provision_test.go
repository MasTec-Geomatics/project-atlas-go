package provision

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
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
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Run provisioning as the documented host role, never as the fixture owner.
	_, err = db.Exec(ctx, `
CREATE ROLE operator_fixture;
GRANT USAGE ON SCHEMA atlas_auth, audit TO operator_fixture;
GRANT SELECT, INSERT, MAINTAIN ON atlas_auth.users, atlas_auth.external_identities,
    atlas_auth.bootstrap, atlas_auth.reference_roles TO operator_fixture;
GRANT UPDATE(authentication_cutoff,updated_at) ON atlas_auth.users TO operator_fixture;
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

	// IAM-3-B04. No partial employee, link, grant or seal on refusal.
	boot := Request{Action: Bootstrap, Issuer: issuer, Subject: "first", Approval: "IAM-3", Name: "Fixture", Email: "fixture@example.org"}
	t.Run("canceled lock wait records failure", func(t *testing.T) {
		holder, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Rollback(ctx) }()
		if _, err := holder.Exec(ctx, "LOCK TABLE atlas_auth.bootstrap IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			t.Fatal(err)
		}
		blocked, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		result := make(chan error, 1)
		go func() { _, err := Apply(blocked, operator, boot, proof("first")); result <- err }()
		for {
			var waiting bool
			if err := holder.QueryRow(blocked, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='atlas_auth.bootstrap'::regclass AND NOT granted)`).Scan(&waiting); err != nil {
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
        AND (SELECT count(*) FROM atlas_auth.reference_roles)=1
        AND EXISTS(SELECT FROM atlas_auth.bootstrap WHERE user_id=$1)
        AND EXISTS(SELECT FROM atlas_auth.reference_roles WHERE subject=$2 AND role='admin')
        AND (SELECT count(*) FROM audit.iam_events WHERE action='bootstrap' AND outcome='success')=1
        AND (SELECT count(*) FROM audit.iam_events WHERE action='bootstrap' AND outcome='denied')=6`, a.id, a.subject)

	assertState(`SELECT count(*)=5 AND count(DISTINCT correlation_id)=1 FROM audit.iam_events WHERE outcome='success'`)
	unsafe := boot
	unsafe.Approval = "https://invite/secret"
	deny(unsafe, proof(a.subject))
	assertState(`SELECT NOT EXISTS(SELECT FROM audit.iam_events WHERE safe_changes::text LIKE '%invite%')`)

	// IAM-3-L03/L04. A different verified pair with the same contact details
	// cannot be folded into the existing employee by inference.
	if _, err := db.Exec(ctx, `INSERT INTO atlas_auth.reference_roles (issuer,subject,role,granted_by)
        VALUES ($1,'viewer','viewer','legacy'),($1,'viewer','operator','legacy'),($1,'recovery','admin','legacy')`, issuer); err != nil {
		t.Fatal(err)
	}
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
	viewer := apply(link)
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
	recovery := apply(link)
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
	// staged pair and every copied grant, while preserving the refusal audit.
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
        AND (SELECT count(*) FROM atlas_auth.reference_roles WHERE subject IN ($2,'replacement') AND role='admin')=2`, a.id, a.subject)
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

func TestCommitRejected(t *testing.T) {
	for _, tc := range []struct {
		err      error
		rejected bool
	}{
		{pgx.ErrTxCommitRollback, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "23505"}, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "40001"}, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "40P01"}, true},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "40003"}, false},
		{&pgconn.PgError{Severity: "ERREUR", SeverityUnlocalized: "ERROR", Code: "08007"}, false},
		{&pgconn.PgError{SeverityUnlocalized: "FATAL", Code: "40001"}, false},
		{context.Canceled, false},
		{context.DeadlineExceeded, false},
	} {
		if commitRejected(tc.err) != tc.rejected {
			t.Errorf("unexpected commit classification for %v", tc.err)
		}
	}
}
