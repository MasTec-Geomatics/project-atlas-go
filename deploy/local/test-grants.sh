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
    AND has_table_privilege('atlas_iam','audit.iam_events','INSERT')" | grep -x t >/dev/null
psql -Xw -v ON_ERROR_STOP=1 -d reference -Atc "SELECT has_table_privilege('atlas_api','atlas_etl.datasets','SELECT')
    AND NOT has_table_privilege('atlas_iam','atlas_etl.datasets','SELECT')" | grep -x t >/dev/null

# Authenticate each restricted login over TLS. Keep fixture passwords in the
# grant container and test actual statements, including role assumption.
as_login() (
    export PGUSER="$1" PGPASSWORD
    case "$PGUSER" in
        atlas_api) PGPASSWORD=$ATLAS_API_PASSWORD ;;
        atlas_iam) PGPASSWORD=$ATLAS_IAM_PASSWORD ;;
        atlas_iam_authority) PGPASSWORD=$ATLAS_IAM_AUTHORITY_PASSWORD ;;
        atlas_iam_worker_authority) PGPASSWORD=$ATLAS_IAM_WORKER_AUTHORITY_PASSWORD ;;
        atlas_etl_worker) PGPASSWORD=$ATLAS_ETL_PASSWORD ;;
        atlas_iam_worker) PGPASSWORD=$ATLAS_IAM_WORKER_PASSWORD ;;
        atlas_iam_executor) PGPASSWORD=$ATLAS_EXECUTOR_PASSWORD ;;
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
# No IAM approval exists in this session. Only the constrained denial
# routine may write on behalf of the ordinary API login.
expect_denied atlas_api -d atlas -c "INSERT INTO audit.iam_events(actor_kind,target_type,target_id,action,outcome)
    VALUES ('unauthenticated','role','48201','assign_role','success')"
as_login atlas_api -d atlas -c "SELECT audit.deny_policy(0,'fixture','missing',48201,0,'assign_role','success')"
psql -Xw -v ON_ERROR_STOP=1 -d atlas -Atc "SELECT count(*)=1 AND bool_and(
    actor_kind='unauthenticated' AND outcome='denied' AND reason_code='policy_denied')
    FROM audit.iam_events WHERE target_type='role' AND target_id='48201' AND action='assign_role'" | grep -x t >/dev/null
expect_denied atlas_iam -d atlas -c "SELECT audit.deny_policy(0,'fixture','missing',48201,0,'assign_role','policy_denied')"
for table in atlas_auth.external_identities atlas_auth.bootstrap audit.iam_events; do
    expect_denied atlas_api -d atlas -c "DELETE FROM $table WHERE false"
done
for login in atlas_iam atlas_iam_authority atlas_iam_worker_authority; do
    as_login "$login" -d atlas -c 'SELECT 1'
    expect_denied "$login" -d reference -c 'SELECT 1'
done
for login in atlas_iam_authority atlas_iam_worker_authority; do
    as_login "$login" -d atlas -Atc "SELECT has_function_privilege(
        'atlas_auth.approve_transaction(text,integer,bytea,jsonb)','EXECUTE')" | grep -x t >/dev/null
    expect_denied "$login" -d atlas -c 'SELECT * FROM atlas_auth.database_operations'
    expect_denied "$login" -d atlas -c 'UPDATE atlas_auth.database_operations SET current_intent=false WHERE false'
    expect_denied "$login" -d atlas -c "UPDATE atlas_auth.users SET status='inactive' WHERE false"
    expect_denied "$login" -d atlas -c 'SET ROLE atlas_iam'
    expect_denied "$login" -d atlas -c 'SET ROLE atlas_iam_worker'
    for writer in atlas_iam atlas_iam_worker atlas_api; do
        expect_denied "$writer" -d atlas -c "SET ROLE $login"
    done
done
for login in atlas_iam atlas_iam_worker; do
    as_login "$login" -d atlas -Atc "SELECT NOT has_function_privilege(
        'atlas_auth.approve_transaction(text,integer,bytea,jsonb)','EXECUTE')" | grep -x t >/dev/null
    expect_denied "$login" -d atlas -c "SELECT atlas_auth.approve_transaction(
        pg_current_xact_id()::text,pg_backend_pid(),sha256('fixture'::bytea),jsonb_build_object('Scope','manager'))"
    expect_denied "$login" -d atlas -c "SET session_replication_role='replica'"
done
for login in atlas_iam atlas_iam_worker atlas_iam_authority atlas_iam_worker_authority; do
    for table in atlas_auth.transaction_approvals atlas_auth.database_authorizations; do
        expect_denied "$login" -d atlas -c "SELECT * FROM $table"
        expect_denied "$login" -d atlas -c "DELETE FROM $table WHERE false"
        expect_denied "$login" -d atlas -c "INSERT INTO $table DEFAULT VALUES"
    done
    expect_denied "$login" -d atlas -c 'UPDATE atlas_auth.database_authorizations SET cause=NULL WHERE false'
    expect_denied "$login" -d atlas -c 'UPDATE atlas_auth.transaction_approvals SET digest=NULL WHERE false'
done
expect_denied atlas_etl_worker -d atlas -c 'SELECT 1'
expect_denied atlas_iam_executor -d atlas -c 'SELECT 1'
for login in atlas_api atlas_etl_worker; do
    as_login "$login" -d reference -c 'SELECT id FROM atlas_jobs.river_job LIMIT 0'
    expect_denied "$login" -d reference -c 'SET ROLE atlas_iam_executor'
    expect_denied "$login" -d reference -c 'SET ROLE atlas_iam'
    expect_denied "$login" -d reference -c 'SET ROLE atlas_role_owner'
    expect_denied "$login" -d reference -c 'SET ROLE atlas_signal_owner'
    expect_denied "$login" -d reference -c 'SELECT atlas_iam.inspect(1)'
    expect_denied "$login" -d reference -c 'DELETE FROM atlas_iam.binding WHERE false'
    expect_denied "$login" -d reference -c 'CREATE ROLE forbidden'
    expect_denied "$login" -d reference -c 'SELECT * FROM atlas_iam_jobs.river_job'
done
as_login atlas_api -d reference -c "INSERT INTO atlas_jobs.river_job (kind,args,max_attempts) VALUES ('fixture','{}',1)"
as_login atlas_etl_worker -d reference -c "UPDATE atlas_jobs.river_job SET state='running' WHERE kind='fixture' RETURNING id"
as_login atlas_iam_worker -d reference -c "BEGIN;
    INSERT INTO atlas_iam_jobs.river_job (kind,args,max_attempts) VALUES ('fixture','{}',1);
    UPDATE atlas_iam_jobs.river_job SET state='running' WHERE kind='fixture' RETURNING id;
    ROLLBACK"
expect_denied atlas_iam_worker -d reference -c 'SELECT * FROM atlas_jobs.river_job'
expect_denied atlas_iam_executor -d reference -c 'SELECT * FROM atlas_iam_jobs.river_job'
for login in atlas_iam_worker atlas_iam_executor; do
    expect_denied "$login" -d reference -c 'SELECT * FROM atlas_etl.staged_features'
    expect_denied "$login" -d reference -c 'SELECT * FROM atlas_iam.accounts'
done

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

# Deliberately misconfigure a disposable login. Even if preflight was
# skipped, a statement in replica mode must still reach the write guard.
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'GRANT SET ON PARAMETER session_replication_role TO atlas_iam'
if result=$(as_login atlas_iam -d atlas -c 'SET session_replication_role=replica' \
    -c "UPDATE atlas_auth.users SET status='inactive' WHERE false" 2>&1); then
    echo "IAM guard did not run in replica mode" >&2
    exit 1
fi
grep -q 'IAM writes require normal trigger processing' <<<"$result"
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'REVOKE SET ON PARAMETER session_replication_role FROM atlas_iam'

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
reject_reuse 'GRANT SET ON PARAMETER session_replication_role TO atlas_iam' atlas_iam \
    'REVOKE SET ON PARAMETER session_replication_role FROM atlas_iam'
reject_reuse 'GRANT ALTER SYSTEM ON PARAMETER session_replication_role TO atlas_iam' atlas_iam \
    'REVOKE ALTER SYSTEM ON PARAMETER session_replication_role FROM atlas_iam'
reject_reuse 'GRANT atlas_iam_authority TO atlas_iam' atlas_iam \
    'REVOKE atlas_iam_authority FROM atlas_iam'
reject_reuse 'CREATE SCHEMA approval_fixture AUTHORIZATION atlas_iam_authority' atlas_iam_authority \
    'ALTER SCHEMA approval_fixture OWNER TO CURRENT_USER'
reject_reuse 'ALTER ROLE atlas_iam_worker_authority IN DATABASE atlas SET search_path=public' atlas_iam_worker_authority \
    'ALTER ROLE atlas_iam_worker_authority IN DATABASE atlas RESET search_path'

# Reject a reused runtime role that can already reach another worker's data.
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'GRANT USAGE ON SCHEMA atlas_etl TO atlas_iam_executor'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted an executor with private ETL access" >&2
    exit 1
fi
grep -q 'unexpected cross-database or worker privileges' <<<"$result"
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'REVOKE USAGE ON SCHEMA atlas_etl FROM atlas_iam_executor'

# A direct database grant survives revocation from PUBLIC.
for login in atlas_iam_authority atlas_iam_worker_authority; do
    psql -Xw -v ON_ERROR_STOP=1 -d reference -c "GRANT CONNECT ON DATABASE reference TO $login"
    if result=$(sh /setup/api-logins.sh 2>&1); then
        echo "Accepted an approval login with Reference access" >&2
        exit 1
    fi
    grep -q 'unexpected cross-database or worker privileges' <<<"$result"
    psql -Xw -v ON_ERROR_STOP=1 -d reference -c "REVOKE CONNECT ON DATABASE reference FROM $login"
done

# A prior column grant would survive GRANT-only setup. Refuse that login.
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'GRANT UPDATE(email) ON atlas_auth.users TO atlas_api'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted a writable ordinary API login" >&2
    exit 1
fi
grep -q 'ordinary API login has IAM write privileges' <<<"$result"
