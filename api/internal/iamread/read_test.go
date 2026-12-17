package iamread

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestIAMReads(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("atlas"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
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
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	exec(`INSERT INTO atlas_auth.users(name,email,status) VALUES
        ('owner','owner@example.org','active'),('member','member@example.org','active'),('pending','pending@example.org','pending');
      INSERT INTO atlas_auth.external_identities(user_id,issuer,subject)
        SELECT id,'https://fixture.example.org',name FROM atlas_auth.users WHERE status='active';
      INSERT INTO atlas_auth.bootstrap(user_id) VALUES (1);
      INSERT INTO atlas_auth.roles(name) VALUES ('Read catalog');
      INSERT INTO atlas_auth.role_permissions(role_id,permission) VALUES (4,'view_reference'),(4,'view_profile');
      INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES(1,3),(2,1),(2,4);
      INSERT INTO atlas_auth.policy_activation DEFAULT VALUES;`)

	// IAM-5-E01. Preserve the exact assignment instances and all contributing
	// roles, even when an overlapping grant contributes no new permission.
	roles, err := Roles(ctx, db, 3)
	if err != nil || len(roles) != 1 || roles[0].Name != "Read catalog" || roles[0].Retired ||
		!slices.Equal(roles[0].Permissions, []string{"view_profile", "view_reference"}) {
		t.Fatalf("roles: %+v %v", roles, err)
	}
	catalog, err := Permissions(ctx, db)
	if err != nil || !slices.Contains(catalog, Permission{Name: "review_audit", Administrative: true}) {
		t.Fatalf("permission catalog: %v %v", catalog, err)
	}
	access, err := Effective(ctx, db, 2)
	if err != nil || !slices.Equal(access.Permissions, []string{"use_application", "view_profile", "view_reference"}) ||
		len(access.Assignments) != 2 || access.Assignments[0].RoleID != 1 || access.Assignments[1].RoleID != roles[0].ID ||
		access.Assignments[1].Version != roles[0].Version || access.Assignments[1].AssignmentID == "" ||
		!slices.Equal(access.Assignments[1].Permissions, roles[0].Permissions) {
		t.Fatalf("effective: %+v %v", access, err)
	}
	exec(`DELETE FROM atlas_auth.user_roles WHERE user_id=2 AND role_id=4;
      INSERT INTO atlas_auth.user_roles(user_id,role_id) VALUES (2,4);
      UPDATE atlas_auth.roles SET retired_at=clock_timestamp() WHERE id=4;`)
	changed, err := Effective(ctx, db, 2)
	if err != nil || len(changed.Assignments) != 2 || changed.Assignments[1].AssignmentID == access.Assignments[1].AssignmentID ||
		!slices.Equal(changed.Permissions, []string{"use_application", "view_profile"}) || len(changed.Assignments[1].Permissions) != 0 {
		t.Fatalf("replaced assignment and retired role: %+v %v", changed, err)
	}
	exec(`UPDATE atlas_auth.external_identities SET retired_at=clock_timestamp() WHERE user_id=2;`)
	links, err := Links(ctx, db, 2)
	if err != nil || len(links) != 1 || !links[0].Retired || links[0].Subject != "member" {
		t.Fatalf("links: %+v %v", links, err)
	}
	unlinked, err := Effective(ctx, db, 2)
	if err != nil || len(unlinked.Permissions) != 0 || unlinked.Permissions == nil {
		t.Fatalf("unlinked: %+v %v", unlinked, err)
	}
	empty, err := Effective(ctx, db, 3)
	if err != nil || len(empty.Assignments) != 0 || empty.Assignments == nil || empty.Permissions == nil {
		t.Fatalf("pending employee: %+v %v", empty, err)
	}

	// IAM-5-S03. Confirmed effects no longer appear as pending.
	exec(`INSERT INTO atlas_auth.database_operations(user_id,generation,action,desired,desired_group,urgent)
        VALUES(2,1,'disable','disabled','',true);
      UPDATE atlas_auth.users SET status='inactive' WHERE id=2;
      UPDATE atlas_auth.provider_revocations SET state='confirmed' WHERE user_id=2;`)
	employees, err := Employees(ctx, db, 1)
	if err != nil || len(employees) != 2 || employees[0].ID != 2 || employees[0].Version < 1 ||
		!slices.Equal(employees[0].PendingEffects, []string{"database_suspension"}) || employees[1].PendingEffects == nil || employees[0].DatabaseSuspension != "pending" || employees[1].DatabaseSuspension != "none" {
		t.Fatalf("employee page: %+v %v", employees, err)
	}
	exec(`UPDATE atlas_auth.database_suspensions SET state='confirmed' WHERE user_id=2`)
	employees, err = Employees(ctx, db, 1)
	if err != nil || len(employees) != 2 || employees[0].DatabaseSuspension != "confirmed" || len(employees[0].PendingEffects) > 0 {
		t.Fatalf("completed suspension: %+v %v", employees, err)
	}
	exec(`INSERT INTO atlas_auth.enrollments(user_id,action,issuer,subject,requested_by,independent,expires_at,state)
      VALUES (3,'invite','canary','canary',1,false,clock_timestamp()+interval '1 hour','ambiguous'),
             (3,'link','canary','other',1,false,clock_timestamp()-interval '1 hour','proved')`)
	invitations, err := Enrollments(ctx, db, 3)
	if err != nil || len(invitations) != 2 || invitations[0].State != "ambiguous" || invitations[1].State != "expired" ||
		invitations[0].ID == "" || invitations[0].RequestedBy != 1 {
		t.Fatalf("enrollment statuses: %v", err)
	}
	details, err := json.Marshal(invitations)
	if err != nil || strings.Contains(string(details), "canary") {
		t.Fatal("enrollment read leaked provider fields")
	}
	enrollments, err := Enrollments(ctx, db, 2)
	if err != nil || enrollments == nil || len(enrollments) != 0 {
		t.Fatalf("enrollment scope: %+v %v", enrollments, err)
	}

	// IAM-5-U01. The reader cannot fetch principal names or arbitrary JSON.
	// Unknown free-form codes and identifiers are never echoed either.
	exec(`INSERT INTO audit.iam_events(actor_kind,service_principal,target_type,target_id,action,outcome,reason_code,safe_changes)
      VALUES ('service','canary','canary','canary','canary','canary','canary','{"before":"canary"}');
      INSERT INTO audit.iam_events(actor_kind,actor_id,target_type,target_id,action,outcome,reason_code)
      VALUES ('employee',1,'employee','2','deactivate','success','approved');
      CREATE ROLE audit_reader;
      GRANT USAGE ON SCHEMA audit, atlas_auth TO audit_reader;
      GRANT SELECT(name) ON atlas_auth.permissions TO audit_reader;
      GRANT SELECT(id,occurred_at,actor_id,actor_kind,target_type,target_id,action,outcome,reason_code,correlation_id)
        ON audit.iam_events TO audit_reader;`)
	config := db.Config()
	config.ConnConfig.RuntimeParams["role"] = "audit_reader"
	reader, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err := reader.Exec(ctx, "SELECT safe_changes FROM audit.iam_events LIMIT 1"); err == nil {
		t.Fatal("audit reader could read arbitrary change documents")
	}
	events, err := Audit(ctx, reader, 0)
	if err != nil || len(events) < 2 || events[0].ActorID != 1 || events[0].Action != "deactivate" ||
		events[0].TargetID != "2" || events[0].Outcome != "success" || events[0].ReasonCode != "approved" ||
		events[0].CorrelationID == "" || events[0].OccurredAt.IsZero() {
		t.Fatalf("audit events: %v", err)
	}
	encoded, err := json.Marshal(events)
	if err != nil || strings.Contains(string(encoded), "canary") {
		t.Fatal("audit output failed redaction")
	}
	next, err := Audit(ctx, reader, events[0].ID)
	if err != nil || len(next) == 0 || next[0].ID != events[1].ID {
		t.Fatalf("audit cursor: %v", err)
	}
}
