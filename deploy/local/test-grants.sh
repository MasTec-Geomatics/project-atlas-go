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
for table in atlas_auth.external_identities atlas_auth.bootstrap audit.iam_events; do
    expect_denied atlas_api -d atlas -c "DELETE FROM $table WHERE false"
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

# Reject a reused runtime role that can already reach another worker's data.
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'GRANT USAGE ON SCHEMA atlas_etl TO atlas_iam_executor'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted an executor with private ETL access" >&2
    exit 1
fi
grep -q 'unexpected cross-database or worker privileges' <<<"$result"
psql -Xw -v ON_ERROR_STOP=1 -d reference -c 'REVOKE USAGE ON SCHEMA atlas_etl FROM atlas_iam_executor'

# A prior column grant would survive GRANT-only setup. Refuse that login.
psql -Xw -v ON_ERROR_STOP=1 -d atlas -c 'GRANT UPDATE(email) ON atlas_auth.users TO atlas_api'
if result=$(sh /setup/api-logins.sh 2>&1); then
    echo "Accepted a writable ordinary API login" >&2
    exit 1
fi
grep -q 'ordinary API login has IAM write privileges' <<<"$result"
