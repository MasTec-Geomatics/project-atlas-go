#!/usr/bin/env bash
# Executed only inside the disposable grant container by test-startup.sh.
set -euo pipefail
if [[ "${PGUSER:-}" != atlas_fixture || "${PGHOST:-}" != postgis || ! -f /setup/api-logins.sh ]]; then
    echo "Run test-startup.sh to create the disposable cluster" >&2
    exit 1
fi
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'SELECT 1 FROM atlas_auth.reference_roles LIMIT 0'
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'SELECT 1 FROM atlas_etl.datasets LIMIT 0'

# Apply grants again against existing logins without rotating passwords.
sh /setup/api-logins.sh
psql -Xw -v ON_ERROR_STOP=1 -d atlas -Atc "SELECT has_column_privilege('atlas_api','atlas_auth.users','id','SELECT')
    AND NOT has_table_privilege('atlas_api','audit.iam_events','INSERT')
    AND has_table_privilege('atlas_admin','audit.iam_events','INSERT')" | grep -x t >/dev/null
psql -Xw -v ON_ERROR_STOP=1 -d reference -Atc "SELECT has_table_privilege('atlas_api','atlas_etl.datasets','SELECT')
    AND NOT has_table_privilege('atlas_admin','atlas_etl.datasets','SELECT')" | grep -x t >/dev/null

# Authenticate each restricted login over TLS. Keep fixture passwords in the
# grant container and test actual statements, including role assumption.
as_login() (
    export PGUSER="$1" PGPASSWORD
    case "$PGUSER" in
        atlas_api) PGPASSWORD=$ATLAS_API_PASSWORD ;;
        atlas_admin) PGPASSWORD=$ATLAS_ADMIN_PASSWORD ;;
        atlas_etl_worker) PGPASSWORD=$ATLAS_ETL_PASSWORD ;;
        *) exit 1 ;;
    esac
    shift
    psql -Xw -v ON_ERROR_STOP=1 -v VERBOSITY=verbose "$@"
)

expect_denied() {
    local result
    if result=$(as_login "$@" 2>&1) || ! grep -Eq '42501|permission denied for database' <<<"$result"; then
        echo "Expected PostgreSQL permission denial for $*" >&2
        exit 1
    fi
}
as_login atlas_api -d atlas -c 'SELECT id FROM atlas_auth.users LIMIT 0'
as_login atlas_api -d atlas -c "SELECT audit.deny_permission(0,'view_reference','invalid_session')"
expect_denied atlas_api -d atlas -c "INSERT INTO audit.iam_events(actor_kind,target_type,target_id,action,outcome)
    VALUES ('unauthenticated','role','48201','assign_role','success')"
expect_denied atlas_api -d atlas -c 'SELECT email FROM atlas_auth.users'
expect_denied atlas_api -d atlas -c "UPDATE atlas_auth.users SET status='inactive' WHERE false"
expect_denied atlas_api -d atlas -c 'SET ROLE atlas_admin'
for table in atlas_auth.external_identities atlas_auth.user_roles atlas_auth.bootstrap audit.iam_events; do
    expect_denied atlas_api -d atlas -c "DELETE FROM $table WHERE false"
done
as_login atlas_admin -d atlas -c "BEGIN;
    INSERT INTO atlas_auth.users(name,email,status) VALUES('fixture','fixture@example.org','active');
    SELECT atlas_auth.full_admin(1);
    UPDATE atlas_auth.roles SET name=name WHERE false;
    DELETE FROM atlas_auth.user_roles WHERE false;
    ROLLBACK"
expect_denied atlas_admin -d atlas -c 'UPDATE atlas_auth.external_identities SET subject=subject WHERE false'
expect_denied atlas_admin -d atlas -c 'UPDATE atlas_auth.users SET email=email WHERE false'
expect_denied atlas_admin -d atlas -c 'SELECT id FROM audit.iam_events LIMIT 0'
expect_denied atlas_admin -d atlas -c 'DELETE FROM audit.iam_events WHERE false'
expect_denied atlas_admin -d atlas -c 'SET session_replication_role=replica'
expect_denied atlas_admin -d atlas -c 'CREATE ROLE forbidden'
expect_denied atlas_admin -d reference -c 'SELECT 1'
expect_denied atlas_etl_worker -d atlas -c 'SELECT 1'
for login in atlas_api atlas_etl_worker; do
    as_login "$login" -d reference -c 'SELECT id FROM atlas_jobs.river_job LIMIT 0'
    expect_denied "$login" -d reference -c 'SET ROLE atlas_admin'
    expect_denied "$login" -d reference -c 'CREATE ROLE forbidden'
done
as_login atlas_api -d reference -c "INSERT INTO atlas_jobs.river_job (kind,args,max_attempts) VALUES ('fixture','{}',1)"
as_login atlas_etl_worker -d reference -c "UPDATE atlas_jobs.river_job SET state='running' WHERE kind='fixture' RETURNING id"

# Verify future publication grants without widening an existing projection.
as_login atlas_etl_worker -d reference -c '
    SELECT id FROM atlas_etl.datasets LIMIT 0;
    SELECT artifact_digest, stage_run_id FROM atlas_etl.stage_artifacts LIMIT 0;
    UPDATE atlas_etl.executions SET status=status WHERE false;
    CREATE TEMP TABLE stage(id int);
    CREATE TABLE hydro.fixture(id int, restricted text);
    REVOKE SELECT ON hydro.fixture FROM reference_reader;
    CREATE VIEW hydro.fixture_tx AS SELECT id FROM hydro.fixture;'
sh /setup/api-logins.sh
psql -Xw -v ON_ERROR_STOP=1 -d reference -Atc "SELECT has_table_privilege('reference_reader','hydro.fixture_tx','SELECT')
    AND NOT has_table_privilege('reference_reader','hydro.fixture','SELECT')
    AND has_table_privilege('reference_maintainer','hydro.fixture','UPDATE')
    AND NOT has_schema_privilege('reference_reader','atlas_etl','USAGE')" | grep -x t >/dev/null

# Repeat setup must reject a login capable of disabling enforcement,
# inheriting its paired role, owning objects or overriding session defaults.
reject_reuse() {
    psql -Xw -v ON_ERROR_STOP=1 -d atlas -c "$1"
    if result=$(sh /setup/api-logins.sh 2>&1); then
        echo "Accepted unsafe login $2" >&2
        exit 1
    fi
    grep -q "Unsafe runtime login $2" <<<"$result"
    psql -Xw -v ON_ERROR_STOP=1 -d atlas -c "$3"
}
reject_reuse 'GRANT SET ON PARAMETER session_replication_role TO atlas_admin' atlas_admin \
    'REVOKE SET ON PARAMETER session_replication_role FROM atlas_admin'
reject_reuse 'GRANT ALTER SYSTEM ON PARAMETER session_replication_role TO atlas_api' atlas_api \
    'REVOKE ALTER SYSTEM ON PARAMETER session_replication_role FROM atlas_api'
reject_reuse 'GRANT atlas_admin TO atlas_api' atlas_api \
    'REVOKE atlas_admin FROM atlas_api'
reject_reuse 'CREATE SCHEMA test_owner AUTHORIZATION atlas_admin' atlas_admin \
    'ALTER SCHEMA test_owner OWNER TO CURRENT_USER'
reject_reuse 'ALTER ROLE atlas_admin IN DATABASE atlas SET search_path=public' atlas_admin \
    'ALTER ROLE atlas_admin IN DATABASE atlas RESET search_path'

# Reject direct privileges from a previous deployment.
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'GRANT CONNECT ON DATABASE reference TO atlas_admin'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted an administration login with Reference access" >&2
    exit 1
fi
grep -q 'unexpected cross-database privileges' <<<"$result"
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'REVOKE CONNECT ON DATABASE reference FROM atlas_admin'

psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'GRANT UPDATE(subject) ON atlas_auth.external_identities TO atlas_admin'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted an administration login able to rewrite identities" >&2
    exit 1
fi
grep -q 'excess administration privileges' <<<"$result"
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'REVOKE UPDATE(subject) ON atlas_auth.external_identities FROM atlas_admin'

psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'GRANT CREATE ON SCHEMA atlas_auth TO atlas_admin'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted a runtime login able to create authorization objects" >&2
    exit 1
fi
grep -q 'unexpected schema privileges' <<<"$result"
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'REVOKE CREATE ON SCHEMA atlas_auth FROM atlas_admin'

# A prior column grant would survive GRANT-only setup. Refuse that login.
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'GRANT UPDATE(email) ON atlas_auth.users TO atlas_api'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted a writable ordinary API login" >&2
    exit 1
fi
grep -q 'ordinary API login has write privileges' <<<"$result"
