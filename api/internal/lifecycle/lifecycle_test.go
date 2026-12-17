package lifecycle

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/identity"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/lifecycle/lifecycledb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

type providerFixture struct {
	sends, lookups, revoked atomic.Int64
	timeout                 bool
	revokeErr               error
}

func (p *providerFixture) Invite(_ context.Context, i Invitation) (string, error) {
	p.sends.Add(1)
	if p.timeout || i.ID == "" || i.Email == "" || i.Issuer != "fixture" || !i.ExpiresAt.After(time.Now()) {
		return "", errors.New("invitation-url-canary")
	}
	return Sent, nil
}

func (p *providerFixture) Lookup(context.Context, Invitation) (string, error) {
	p.lookups.Add(1)
	return Sent, nil
}

func (p *providerFixture) VerifyInvitation(_ context.Context, id, issuer, subject string) (bool, error) {
	return id != "" && issuer == "fixture" && subject == "provider-bound", nil
}

func (p *providerFixture) Revoke(context.Context, string, string) error {
	p.revoked.Add(1)
	return p.revokeErr
}

type pausedProvider struct {
	*providerFixture
	started, resume chan struct{}
}

func (p *pausedProvider) Invite(ctx context.Context, i Invitation) (string, error) {
	state, err := p.providerFixture.Invite(ctx, i)
	close(p.started)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-p.resume:
		return state, err
	}
}

func (p *pausedProvider) Revoke(ctx context.Context, issuer, subject string) error {
	close(p.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.resume:
		return p.providerFixture.Revoke(ctx, issuer, subject)
	}
}

func TestEnrollmentInput(t *testing.T) {
	for _, action := range []string{"prove", "confirm"} {
		req := Change{Key: strings.Repeat("é", 64), Action: action, EnrollmentID: "a1b2c3d4-1234-4567-8abc-123456789abc"}
		if action == "confirm" {
			req.UserID, req.Version = 1, 1
		}
		if !req.valid() {
			t.Errorf("%s rejected valid enrollment", action)
		}
		long := req
		long.Key += "a"
		if long.valid() {
			t.Errorf("%s accepted key over 128 bytes", action)
		}
		req.EnrollmentID = "a1b2c3d4_1234_4567_8abc_123456789abc"
		if req.valid() {
			t.Errorf("%s accepted invalid UUID separators", action)
		}
	}
}

func TestEmployeeLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if container != nil {
		t.Cleanup(func() {
			c, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			if err := container.Terminate(c); err != nil {
				t.Error(err)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, migrations.Atlas, dsn); err != nil {
		t.Fatal(err)
	}
	owner, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(query string, args ...any) {
		t.Helper()
		var ok bool
		if err := owner.QueryRow(ctx, query, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("unexpected state %s: %v", query, err)
		}
	}
	exec(`
CREATE ROLE lifecycle_fixture;
GRANT USAGE ON SCHEMA atlas_auth,audit TO lifecycle_fixture;
GRANT SELECT ON atlas_auth.policy_activation,atlas_auth.effective_permissions,atlas_auth.permissions TO lifecycle_fixture;
GRANT SELECT,INSERT ON atlas_auth.users,atlas_auth.external_identities,atlas_auth.lifecycle_receipts,atlas_auth.enrollments TO lifecycle_fixture;
GRANT SELECT ON atlas_auth.external_effects,atlas_auth.provider_revocations TO lifecycle_fixture;
GRANT UPDATE(name,email,status,updated_at) ON atlas_auth.users TO lifecycle_fixture;
GRANT UPDATE(retired_at) ON atlas_auth.external_identities TO lifecycle_fixture;
GRANT UPDATE(state) ON atlas_auth.lifecycle_receipts,atlas_auth.provider_revocations TO lifecycle_fixture;
GRANT UPDATE(state,subject,expires_at) ON atlas_auth.enrollments TO lifecycle_fixture;
GRANT INSERT ON audit.iam_events TO lifecycle_fixture;
INSERT INTO atlas_auth.users(name,email,status) SELECT 'user'||i,'canary@example.org','active' FROM generate_series(1,4) i;
INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) SELECT id,'fixture',name FROM atlas_auth.users;
INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (1,3),(2,3),(3,3),(4,1);
INSERT INTO atlas_auth.bootstrap(user_id) VALUES (1);
INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;`)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["role"] = "lifecycle_fixture"
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	deadline, _ := ctx.Deadline()
	proof := func(id int64, subject string) identity.Subject {
		return identity.Subject{Issuer: "fixture", Subject: subject, EmployeeID: id, AuthenticatedAt: time.Now(), ExpiresAt: deadline.Add(time.Minute)}
	}
	a, b, c := proof(1, "user1"), proof(2, "user2"), proof(3, "user3")
	p := &providerFixture{revokeErr: errors.New("session-token-canary")}
	var provider Provider = p
	change := func(actor identity.Subject, req Change, want error) Result {
		t.Helper()
		r, err := Apply(ctx, db, provider, actor, req)
		if !errors.Is(err, want) || (want == nil && (r.UserID < 1 || r.Version < 1 || r.OperationID == "")) || (want != nil && r != (Result{})) {
			t.Fatalf("%s returned %+v %v, want %v", req.Action, r, err, want)
		}
		return r
	}
	version := func(id int64) int64 {
		t.Helper()
		var v int64
		if err := owner.QueryRow(ctx, "SELECT version FROM atlas_auth.users WHERE id=$1", id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	// IAM-5-I01..03. Both requests race on the same grant decision.
	create := Change{Key: "create-canary", Action: "create_employee", Name: "New", Email: "new-canary@example.com"}
	change(proof(4, "user4"), create, ErrDenied)
	type reply struct {
		r   Result
		err error
	}
	// Run a competing decision after the local commit, before the provider returns.
	duringProvider := func(req Change, compete func()) Result {
		t.Helper()
		paused := &pausedProvider{p, make(chan struct{}), make(chan struct{})}
		done := make(chan reply, 1)
		go func() { r, err := Apply(ctx, db, paused, a, req); done <- reply{r, err} }()
		select {
		case <-paused.started:
			func() {
				defer close(paused.resume)
				compete()
			}()
		case out := <-done:
			t.Fatalf("provider not called: %+v", out)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		out := <-done
		if out.err != nil {
			t.Fatal(out.err)
		}
		return out.r
	}
	replies := make(chan reply, 2)
	for range 2 {
		go func() { r, err := Apply(ctx, db, provider, a, create); replies <- reply{r, err} }()
	}
	first, second := <-replies, <-replies
	if first.err != nil || second.err != nil || first.r != second.r || first.r.State != "pending" {
		t.Fatalf("concurrent creates: %+v %+v", first, second)
	}
	pending := first.r
	id := pending.UserID
	assert(`SELECT (SELECT count(*) FROM atlas_auth.users WHERE status='pending')=1 AND (SELECT count(*) FROM audit.iam_events WHERE action='create_employee' AND outcome='success')=1`)
	create.Name = "Other"
	change(a, create, ErrConflict)
	if err := ProofFailure(ctx, db, identity.ErrUnauthenticated); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal(err)
	}
	assert(`SELECT EXISTS(SELECT FROM audit.iam_events WHERE action='prove' AND reason_code='invalid_session' AND target_id='unresolved')`)
	edit := Change{Key: "edit", Action: "edit_employee", UserID: id, Version: pending.Version, Name: "Edited", Email: "new-canary@example.com"}
	edited := change(a, edit, nil)
	edit.Key = "stale"
	change(a, edit, ErrConflict)

	// IAM-5-V01..05. Only provider lookup can reconcile ambiguous delivery.
	invite := Change{Key: "unsupported", Action: "invite", UserID: id, Version: edited.Version, Issuer: "fixture", Subject: "intended-canary"}
	provider = nil
	if r := change(a, invite, nil); r.State != Unsupported {
		t.Fatal(r)
	}
	provider = p
	p.timeout = true
	invite.Key = "invite"
	inv := change(a, invite, nil)
	if inv.State != Ambiguous || inv.EnrollmentID == "" {
		t.Fatal(inv)
	}
	retry := change(a, invite, nil)
	if retry.OperationID != inv.OperationID || retry.State != Sent || p.sends.Load() != 1 || p.lookups.Load() != 1 {
		t.Fatal("blind resend or lost reconciliation")
	}
	if change(a, invite, nil) != retry || p.sends.Load() != 1 || p.lookups.Load() != 1 {
		t.Fatal("non-idempotent provider retry")
	}
	p.timeout = false
	confirm := Change{Key: "confirm", Action: "confirm", UserID: id, Version: edited.Version, EnrollmentID: inv.EnrollmentID}
	change(a, confirm, ErrDenied)
	prove := Change{Key: "prove", Action: "prove", EnrollmentID: inv.EnrollmentID}
	who := proof(0, invite.Subject)
	stale := who
	stale.AuthenticatedAt = time.Now().Add(-6 * time.Minute)
	change(stale, prove, identity.ErrUnauthenticated)
	change(proof(0, "same-email"), prove, ErrDenied)
	change(identity.Subject{}, prove, identity.ErrUnauthenticated)
	receipt := change(who, prove, nil)
	prove.Key = "replay"
	change(who, prove, ErrDenied)
	assert("SELECT status='pending' AND NOT EXISTS(SELECT FROM atlas_auth.external_identities WHERE user_id=$1) FROM atlas_auth.users WHERE id=$1", id)
	active := change(a, confirm, nil)
	if active.State != "active" {
		t.Fatal(active)
	}
	assert("SELECT count(*)=1 FROM atlas_auth.external_identities WHERE user_id=$1 AND subject=$2", id, who.Subject)
	prove.Key = "prove"
	if change(who, prove, nil) != receipt {
		t.Fatal("proof retry after activation")
	}
	confirm.Key = "consumed"
	confirm.Version = active.Version
	change(a, confirm, ErrDenied)
	// A provider that learns the subject after invitation must prove the binding.
	create.Key = "other"
	another := change(a, create, nil)
	invite.Key, invite.UserID, invite.Version, invite.Subject = "bound", another.UserID, another.Version, ""
	bound := change(a, invite, nil)
	prove.EnrollmentID = bound.EnrollmentID
	change(proof(0, "same-email"), prove, ErrDenied)
	change(proof(0, "provider-bound"), prove, nil)
	exec("UPDATE atlas_auth.enrollments SET expires_at=clock_timestamp() WHERE id=$1::text::uuid", bound.EnrollmentID)
	change(a, Change{Key: "expired", Action: "confirm", EnrollmentID: bound.EnrollmentID, UserID: another.UserID, Version: another.Version}, ErrDenied)

	// An expired proved reservation from another employee cannot permanently
	// block legitimate account ownership after a new provider-bound proof.
	create.Key = "new-owner"
	next := change(a, create, nil)
	invite.Key, invite.UserID, invite.Version = "fresh-invite", next.UserID, next.Version
	invited := change(a, invite, nil)
	prove.Key, prove.EnrollmentID = "fresh-proof", invited.EnrollmentID
	proved := change(proof(0, "provider-bound"), prove, nil)
	if change(a, Change{Key: "accept", Action: "confirm", EnrollmentID: invited.EnrollmentID, UserID: next.UserID, Version: next.Version}, nil).State != "active" {
		t.Fatal("provider account not activated")
	}
	provider = nil
	if change(proof(0, "provider-bound"), prove, nil) != proved {
		t.Fatal("provider-bound proof replay consulted the provider")
	}
	provider = p
	assert("SELECT state='expired' FROM atlas_auth.enrollments WHERE id=$1::text::uuid", bound.EnrollmentID)

	// An existing account cannot repeat Clerk signup when the first
	// confirmation window lapses. A new exact-pair enrollment needs no send.
	create.Key = "existing-account"
	existing := change(a, create, nil)
	invite.Key, invite.UserID, invite.Version = "existing-invite", existing.UserID, existing.Version
	late := change(a, invite, nil)
	exec("UPDATE atlas_auth.enrollments SET expires_at=clock_timestamp() WHERE id=$1::text::uuid", late.EnrollmentID)
	provider = nil
	start := Change{Key: "existing-link", Action: "link", UserID: existing.UserID, Version: existing.Version, Issuer: "fixture", Subject: "user_existing"}
	exact := change(a, start, nil)
	finish := Change{Key: "existing-confirm", Action: "confirm", UserID: existing.UserID, Version: exact.Version, EnrollmentID: exact.EnrollmentID}
	change(a, finish, ErrDenied)
	prove.Key, prove.EnrollmentID = "existing-proof", exact.EnrollmentID
	change(proof(0, "wrong"), prove, ErrDenied)
	change(proof(0, start.Subject), prove, nil)
	assert("SELECT status='pending' AND NOT EXISTS(SELECT FROM atlas_auth.external_identities WHERE user_id=$1) FROM atlas_auth.users WHERE id=$1", existing.UserID)
	if r := change(a, finish, nil); r.State != "active" {
		t.Fatal(r)
	}
	assert("SELECT count(*)=1 FROM atlas_auth.external_identities WHERE user_id=$1 AND issuer='fixture' AND subject='user_existing'", existing.UserID)
	provider = p

	// A contact change during delivery expires the challenge, not the evidence.
	create.Key = "contact-change"
	contact := change(a, create, nil)
	invite.Key, invite.UserID, invite.Version = "superseded", contact.UserID, contact.Version
	expired := duringProvider(invite, func() {
		change(b, Change{Action: "edit_employee", Key: "correct", UserID: contact.UserID, Version: contact.Version, Name: "New", Email: "correct@example.org"}, nil)
	})
	if expired.State != "expired" || change(a, invite, nil) != expired {
		t.Errorf("expired invitation: %+v", expired)
	}
	assert("SELECT state='expired' FROM atlas_auth.enrollments WHERE id=$1::text::uuid", expired.EnrollmentID)
	assert("SELECT state='sent' FROM atlas_auth.lifecycle_receipts WHERE operation_id=$1::text::uuid", expired.OperationID)
	assert("SELECT count(*)=1 FROM audit.iam_events WHERE action='provider_invitation' AND outcome='success' AND correlation_id=$1::text::uuid", expired.OperationID)

	// IAM-5-L03, D02, IAM-4-R05..07. Privileged linking and recovery
	// need a different authorizer, and a target cannot approve itself.
	link := Change{Action: "link", Key: "link", UserID: 3, Version: version(3), Issuer: "fixture", Subject: "additional"}
	change(c, link, ErrDenied)
	collision := link
	collision.Subject = "user1"
	change(a, collision, ErrDenied)
	grant := change(a, link, nil)
	prove.Key, prove.EnrollmentID = "additional", grant.EnrollmentID
	change(proof(0, link.Subject), prove, nil)
	confirm = Change{Action: "confirm", Key: "link-confirm", UserID: 3, Version: grant.Version, EnrollmentID: grant.EnrollmentID}
	change(a, confirm, ErrDenied)
	change(c, confirm, ErrDenied)
	exec("DELETE FROM atlas_auth.user_roles WHERE user_id=1 AND role_id=3")
	change(b, confirm, ErrDenied)
	assert("SELECT state='proved' FROM atlas_auth.enrollments WHERE id=$1::text::uuid", grant.EnrollmentID)
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (1,3)")
	linked := change(b, confirm, nil)
	assert("SELECT (safe_changes->>'requested_by')::bigint=1 AND actor_id=2 FROM audit.iam_events WHERE action='confirm' AND correlation_id=$1::text::uuid", linked.OperationID)
	var linkID int64
	if err := owner.QueryRow(ctx, "SELECT id FROM atlas_auth.external_identities WHERE subject='additional'").Scan(&linkID); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"recover", "unlink"} {
		spare := Change{Key: action + "-spare", Action: "link", UserID: 3, Version: version(3), Issuer: "fixture", Subject: "spare-" + action}
		pending := change(a, spare, nil)
		req := Change{Key: action, Action: action, UserID: 3, Version: version(3), LinkID: linkID}
		if action == "recover" {
			req.Issuer, req.Subject = "fixture", "new-account"
		}
		decision := change(a, req, nil)
		if action == "recover" {
			prove.Key, prove.EnrollmentID = "new-account", decision.EnrollmentID
			change(proof(0, req.Subject), prove, nil)
		}
		confirm.Key, confirm.EnrollmentID, confirm.Version = action+"-confirm", decision.EnrollmentID, decision.Version
		change(a, confirm, ErrDenied)
		change(b, confirm, nil)
		assert("SELECT state='expired' FROM atlas_auth.enrollments WHERE id=$1::text::uuid", pending.EnrollmentID)
		assert("SELECT retired_at IS NOT NULL FROM atlas_auth.external_identities WHERE id=$1", linkID)
		refreshed := c
		refreshed.ExpiresAt = time.Now().Add(time.Hour)
		for _, session := range []identity.Subject{c, refreshed} {
			change(session, create, identity.ErrUnauthenticated)
		}
		c = proof(3, "user3")
		create.Key = action + "-fresh"
		change(c, create, nil)
		if err := owner.QueryRow(ctx, "SELECT id FROM atlas_auth.external_identities WHERE subject='new-account'").Scan(&linkID); err != nil {
			t.Fatal(err)
		}
	}

	// IAM-5-S01..03. Local state takes effect despite remote failure.
	exec("INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES ($1,1)", id)
	link.Key, link.UserID, link.Version, link.Subject = "spare", id, version(id), "spare"
	spare := change(a, link, nil)
	off := Change{Key: "off", Action: "deactivate", Version: version(id), UserID: id}
	inactive := duringProvider(off, func() {
		change(b, Change{Key: "overlap", Action: "reactivate", Version: version(id), UserID: id}, ErrConflict)
		_, err := owner.Exec(ctx, "UPDATE atlas_auth.users SET status='active' WHERE id=$1", id)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "55P03" {
			t.Fatalf("expected direct reactivation to conflict with revocation, got %v", err)
		}
	})
	if inactive.State != "inactive" || change(a, off, nil) != inactive || p.revoked.Load() != 1 {
		t.Fatal("deactivation replay")
	}
	assert(`SELECT (SELECT count(*) FROM atlas_auth.external_effects WHERE user_id=$1 AND kind='provider_revocation' AND state='pending')=1
        AND (SELECT state='not_applicable' FROM atlas_auth.database_suspensions WHERE user_id=$1)
        AND NOT EXISTS(SELECT FROM atlas_auth.database_operations WHERE user_id=$1)
        AND NOT EXISTS(SELECT FROM atlas_auth.user_roles WHERE user_id=$1)
        AND (SELECT state='expired' FROM atlas_auth.enrollments WHERE id=$2::text::uuid)`, id, spare.EnrollmentID)
	_, err = db.Exec(ctx, "UPDATE atlas_auth.external_effects SET state='confirmed' WHERE kind='database_suspension'")
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" {
		t.Fatalf("expected database suspension update to fail with insufficient privilege, got %v", err)
	}
	on := Change{Key: "on", Action: "reactivate", Version: inactive.Version, UserID: id}
	change(a, on, nil)
	assert("SELECT status='active' AND authentication_cutoff IS NOT NULL AND NOT EXISTS (SELECT FROM atlas_auth.user_roles WHERE user_id=$1) FROM atlas_auth.users WHERE id=$1", id)
	// A delayed call cannot revoke a newer session, even if another
	// deactivation made the employee inactive again in the meantime.
	old := operation{accounts: []lifecycledb.AccountsRow{{Issuer: "fixture", Subject: who.Subject}}}
	denyOld := func() {
		t.Helper()
		before := p.revoked.Load()
		if err := old.revoke(ctx, db, p, inactive); err != nil || p.revoked.Load() != before {
			t.Fatalf("stale provider revocation: %v", err)
		}
	}
	denyOld()
	p.revokeErr = nil
	again := Change{Action: "deactivate", Key: "off-again", Version: version(id), UserID: id}
	confirmed := change(a, again, nil)
	if change(a, again, nil) != confirmed || p.revoked.Load() != 2 {
		t.Fatal("successful revocation replay")
	}
	assert(`SELECT count(*) FILTER (WHERE kind='provider_revocation' AND state='confirmed')=1
		AND count(*) FILTER (WHERE kind='database_suspension' AND state='not_applicable')=1
		FROM atlas_auth.external_effects WHERE operation_id=$1::text::uuid`, confirmed.OperationID)
	assert(`SELECT count(*)=1 FROM audit.iam_events WHERE correlation_id=$1::text::uuid
		AND action='provider_revocation' AND outcome='success'`, confirmed.OperationID)
	assert(`SELECT count(*)=1 FROM audit.iam_events WHERE correlation_id=$1::text::uuid
    AND action='database_disable' AND outcome='not_applicable' AND reason_code='no_managed_account'`, confirmed.OperationID)
	if _, err := owner.Exec(ctx, "UPDATE atlas_auth.provider_revocations SET state='not_applicable' WHERE user_id=$1", id); err == nil {
		t.Fatal("provider effect accepted database-only outcome")
	}
	if _, err := owner.Exec(ctx, "UPDATE atlas_auth.database_suspensions SET state='confirmed' WHERE user_id=$1", id); err == nil {
		t.Fatal("terminal effect was overwritten")
	}
	denyOld()
	assert("SELECT NOT EXISTS(SELECT FROM audit.iam_events WHERE to_jsonb(iam_events)::text LIKE '%canary%')")
	assert(`SELECT NOT EXISTS(
        SELECT FROM (
            SELECT to_jsonb(t)::text AS raw FROM atlas_auth.lifecycle_receipts t
            UNION ALL SELECT to_jsonb(t)::text FROM atlas_auth.enrollments t
            UNION ALL SELECT to_jsonb(t)::text FROM atlas_auth.external_effects t
        ) AS persisted WHERE raw LIKE '%session-token-canary%' OR raw LIKE '%invitation-url-canary%')`)

	// Pause between the deactivation commit and the provider call. Contact
	// edits increment the employee version but leave the revocation current.
	queued := operation{actor: a, Change: Change{Key: "contact-off", Action: "deactivate", UserID: 4, Version: version(4)}}
	if err := queued.prepare(ctx, lifecycledb.New(db), p); err != nil {
		t.Fatal(err)
	}
	var deactivation Result
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		deactivation, err = queued.apply(ctx, tx, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	corrected := change(b, Change{Key: "inactive-edit", Action: "edit_employee", UserID: 4, Version: deactivation.Version, Name: "Corrected", Email: "corrected@example.org"}, nil)
	if corrected.Version <= deactivation.Version {
		t.Fatal("contact edit did not advance version")
	}
	before := p.revoked.Load()
	if err := queued.revoke(ctx, db, p, deactivation); err != nil || p.revoked.Load() != before+1 {
		t.Fatalf("contact edit suppressed revocation: %v", err)
	}
	assert(`SELECT state='confirmed' FROM atlas_auth.provider_revocations WHERE operation_id=$1::text::uuid`, deactivation.OperationID)
	assert(`SELECT count(*)=1 FROM audit.iam_events WHERE correlation_id=$1::text::uuid
		AND action='provider_revocation' AND outcome='success'`, deactivation.OperationID)

	// A direct status transition also changes the generation.
	exec("UPDATE atlas_auth.users SET status='active' WHERE id=4")
	assert("SELECT deactivation_id IS NULL FROM atlas_auth.users WHERE id=4")
	exec("UPDATE atlas_auth.users SET status='inactive' WHERE id=4")
	assert(`SELECT EXISTS(SELECT FROM atlas_auth.users u JOIN atlas_auth.provider_revocations r
		ON u.id=r.user_id AND u.deactivation_id=r.operation_id
		WHERE u.id=4 AND r.state='pending' AND r.operation_id<>$1::text::uuid)`, deactivation.OperationID)

	// IAM-6-R06. Run as the worker against the original, superseded address.
	grants, err := os.ReadFile("../../../deploy/local/iam-provider.sql")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD", "worker-proof")
	exec(`CREATE ROLE atlas_iam_worker LOGIN PASSWORD 'worker';
 CREATE ROLE atlas_iam_worker_authority LOGIN PASSWORD 'worker-proof';
 GRANT USAGE ON SCHEMA atlas_auth TO atlas_iam_worker_authority;
 GRANT EXECUTE ON FUNCTION atlas_auth.approve_transaction(text,integer,bytea,jsonb) TO atlas_iam_worker_authority`)
	exec(string(grants))
	cfg = cfg.Copy()
	delete(cfg.ConnConfig.RuntimeParams, "role")
	cfg.ConnConfig.User, cfg.ConnConfig.Password = "atlas_iam_worker", "worker"
	worker, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	recovery := &recoveryProvider{providerFixture: &providerFixture{revokeErr: context.DeadlineExceeded}}
	scan := func() {
		t.Helper()
		if err := Reconcile(ctx, worker, recovery); err != nil {
			t.Fatal(err)
		}
	}
	advance := func() { exec("UPDATE atlas_auth.provider_retries SET due_at=now() WHERE due_at IS NOT NULL") }
	advance()
	// A missing approval must leave both the provider and retry untouched.
	t.Setenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD", "")
	if err := Reconcile(ctx, worker, recovery); err == nil || recovery.revoked.Load() != 0 || len(recovery.cancelled) != 0 {
		t.Fatal("provider called without approval", err)
	}
	t.Setenv("ATLAS_IAM_WORKER_AUTHORITY_PASSWORD", "worker-proof")
	// An interrupted worker's claim must exclude duplicate processing and
	// become eligible again after rollback. Other due work can proceed.
	claim, err := worker.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = claim.Rollback(ctx) }()
	job, err := lifecycledb.New(claim).NextProviderRetry(ctx)
	if err != nil || job.UserID != 4 || job.EnrollmentID != "" {
		t.Fatalf("session revocation not prioritized: %v", err)
	}
	scan()
	if recovery.revoked.Load() != 0 || len(recovery.cancelled) != 1 {
		t.Fatal("claim did not isolate one target")
	}
	if err := claim.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// Shutdown interrupts the provider call without spending a retry.
	exec("UPDATE atlas_auth.provider_retries SET due_at='2000-01-01 UTC' WHERE operation_id=$1::text::uuid", job.OperationID)
	stopping, shutdown := context.WithCancel(ctx)
	defer shutdown()
	interrupted := &stoppingProvider{providerFixture: &providerFixture{}, stop: shutdown}
	if _, err := retryProvider(stopping, worker, interrupted); !errors.Is(err, context.Canceled) {
		t.Errorf("interrupted retry: %v", err)
	}
	assert("SELECT attempts=0 AND due_at='2000-01-01 UTC' FROM atlas_auth.provider_retries WHERE operation_id=$1::text::uuid", job.OperationID)
	scan()
	scan()
	if recovery.revoked.Load() != 1 || len(recovery.cancelled) != 1 || recovery.cancelled[0].ID != expired.EnrollmentID || recovery.cancelled[0].Email != create.Email {
		t.Fatal("stale, premature or misdirected provider retry")
	}
	assert("SELECT count(*)=1 FROM audit.iam_events WHERE correlation_id=$1::text::uuid AND action='invitation_revocation' AND outcome='ambiguous'", expired.OperationID)
	assert("SELECT count(*)=1 FROM audit.iam_events WHERE target_id='4' AND action='provider_revocation' AND outcome='pending'")
	exec("UPDATE atlas_auth.users SET email='new@example.org' WHERE id=4")
	recovery.revokeErr = nil
	advance()
	// A confirmed response still commits when the caller is stopping.
	stopping, shutdown = context.WithCancel(ctx)
	defer shutdown()
	finishing := &stoppingProvider{providerFixture: recovery.providerFixture, stop: shutdown, confirmed: true}
	if _, err := retryProvider(stopping, worker, finishing); err != nil {
		t.Fatal(err)
	}
	assert("SELECT confirmed AND attempts=2 FROM atlas_auth.provider_retries WHERE operation_id=$1::text::uuid", job.OperationID)
	scan()
	advance()
	scan()
	if recovery.revoked.Load() != 2 || len(recovery.cancelled) != 2 || recovery.sends.Load() != 0 || change(a, invite, nil) != expired {
		t.Fatal("lost retry, replayed delivery or revived challenge")
	}
	assert("SELECT count(*)=1 FROM audit.iam_events WHERE correlation_id=$1::text::uuid AND action='invitation_revocation' AND outcome='success'", expired.OperationID)
	assert("SELECT state='confirmed' FROM atlas_auth.provider_revocations WHERE operation_id=(SELECT deactivation_id FROM atlas_auth.users WHERE id=4)")
	assert("SELECT NOT EXISTS(SELECT FROM atlas_auth.provider_retries WHERE recipient IS NOT NULL)")
	exec("UPDATE atlas_auth.users SET status='active' WHERE id=4")
	exec("UPDATE atlas_auth.users SET status='inactive' WHERE id=4")
	recovery.revokeErr = context.DeadlineExceeded
	for range 7 {
		advance()
		scan()
	}
	if recovery.revoked.Load() != 7 {
		t.Fatal("unbounded or incomplete retry")
	}
	assert("SELECT state='pending' FROM atlas_auth.provider_revocations WHERE operation_id=(SELECT deactivation_id FROM atlas_auth.users WHERE id=4)")
	assert("SELECT count(*)=1 FROM audit.iam_events WHERE target_id='4' AND action='provider_revocation' AND outcome='failed'")

	// IAM-6-R06. Capture the original recipient on the first invalidating
	// edit, even if a later address correction sees an expired challenge.
	recovery.revokeErr = nil
	for _, cause := range []string{"rename", "status", "cutoff"} {
		create.Key = "pending-" + cause
		employee := change(a, create, nil)
		invite.Key, invite.UserID, invite.Version = "dispatch-"+cause, employee.UserID, employee.Version
		sent, cancelled := p.sends.Load(), len(recovery.cancelled)
		result := duringProvider(invite, func() {
			switch cause {
			case "rename":
				change(b, Change{Action: "edit_employee", Key: "rename-first", UserID: employee.UserID, Version: employee.Version, Name: "Renamed", Email: create.Email}, nil)
			case "status":
				exec("UPDATE atlas_auth.users SET status='active' WHERE id=$1", employee.UserID)
			case "cutoff":
				exec("UPDATE atlas_auth.users SET authentication_cutoff=clock_timestamp() WHERE id=$1", employee.UserID)
			}
			change(b, Change{Action: "edit_employee", Key: "correct-" + cause, UserID: employee.UserID, Version: version(employee.UserID), Name: "Renamed", Email: "correct@example.org"}, nil)
		})
		scan()
		scan()
		if len(recovery.cancelled) != cancelled+1 || recovery.cancelled[cancelled].ID != result.EnrollmentID || recovery.cancelled[cancelled].Email != create.Email {
			t.Errorf("%s lost or duplicated recipient reconciliation", cause)
		}
		if result.State != "expired" || change(a, invite, nil) != result || p.sends.Load() != sent+1 || recovery.sends.Load() != 0 {
			t.Fatal("superseded invitation reopened or resent")
		}
	}

	// Retire the admitted binding while a writer waits on the policy lock.
	// Another active link keeps the actor's full_admin check true.
	exec("INSERT INTO atlas_auth.external_identities(user_id,issuer,subject) VALUES (1,'fixture','alternate')")
	holder, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, "UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE subject='user1'"); err != nil {
		t.Fatal(err)
	}
	blocked, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	create.Key, create.Name = "blocked", "blocked"
	done := make(chan error, 1)
	go func() { _, err := Apply(blocked, db, provider, a, create); done <- err }()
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
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatalf("retired session: %v", err)
	}
	assert(`SELECT EXISTS(SELECT FROM audit.iam_events WHERE actor_id=1 AND action='create_employee'
		AND outcome='denied' AND reason_code='invalid_session')`)
	change(proof(1, "user1"), create, ErrDenied)
	assert("SELECT NOT EXISTS(SELECT FROM atlas_auth.users WHERE name='blocked')")
	change(proof(1, "alternate"), create, nil)
}

type recoveryProvider struct {
	*providerFixture
	cancelled []Invitation
}

func (p *recoveryProvider) RevokeInvitation(_ context.Context, inv Invitation) error {
	p.cancelled = append(p.cancelled, inv)
	return p.revokeErr
}

type stoppingProvider struct {
	*providerFixture
	stop      context.CancelFunc
	confirmed bool
}

func (p *stoppingProvider) Revoke(ctx context.Context, _, _ string) error {
	p.revoked.Add(1)
	p.stop()
	if p.confirmed {
		return nil
	}
	return ctx.Err()
}
