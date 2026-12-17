#!/bin/sh
# Only for the local Compose cluster, after both migration jobs finish.
set -eu
set -- "$PGPASSWORD" "$ATLAS_API_PASSWORD" "$ATLAS_IAM_PASSWORD" \
    "$ATLAS_ETL_PASSWORD" "$ATLAS_IAM_WORKER_PASSWORD" "$ATLAS_EXECUTOR_PASSWORD" \
    "$ATLAS_IAM_AUTHORITY_PASSWORD" "$ATLAS_IAM_WORKER_AUTHORITY_PASSWORD"
while [ "$#" -gt 0 ]; do
    password=$1
    shift
    for other; do
        if [ "$password" = "$other" ]; then
            echo "Use distinct passwords for every database login" >&2
            exit 1
        fi
    done
done

# Close default connectivity before creating any restricted login.
psql -Xw -v ON_ERROR_STOP=1 -c 'REVOKE ALL ON DATABASE atlas, reference FROM PUBLIC'

ensure_login() {
    # Only fixed role and database names enter SQL. Never interpolate passwords.
    exists=$(psql -XwAt -v ON_ERROR_STOP=1 -c "SELECT 1 FROM pg_roles WHERE rolname='$1'")
    if [ -z "$exists" ]; then
        # psql hashes the password before sending it to the server.
        printf '%s\n%s\n' "$2" "$2" | psql -Xw -v ON_ERROR_STOP=1 --single-transaction \
            -c "CREATE ROLE $1 LOGIN" -c "\\password $1" -c "GRANT CONNECT ON DATABASE $3 TO $1"
    fi
    # Validate as the owner before using an existing login. ETL owns
    # published layers. The other runtime logins must own no objects.
    if ! psql -XwAt -v ON_ERROR_STOP=1 -c "
        SELECT rolcanlogin AND NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls
            OR has_parameter_privilege(r.oid,'session_replication_role','SET')
            OR has_parameter_privilege(r.oid,'session_replication_role','ALTER SYSTEM')
            OR EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid OR roleid=r.oid)
            OR (rolname<>'atlas_etl_worker' AND EXISTS (
                SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass AND refobjid=r.oid AND deptype='o'))
            OR (rolname IN ('atlas_iam','atlas_iam_worker','atlas_iam_authority','atlas_iam_worker_authority')
                AND EXISTS (SELECT FROM pg_db_role_setting WHERE setrole=r.oid)))
        FROM pg_roles r WHERE rolname='$1'" | grep -qx t; then
        echo "Unsafe runtime login $1" >&2
        exit 1
    fi
    PGUSER="$1" PGPASSWORD="$2" psql -XwAt -d "$3" -v ON_ERROR_STOP=1 -c "
        SELECT current_user='$1' AND current_setting('session_replication_role')='origin'" | grep -qx t
}

ensure_login atlas_api "$ATLAS_API_PASSWORD" atlas
ensure_login atlas_iam "$ATLAS_IAM_PASSWORD" atlas
ensure_login atlas_iam_authority "$ATLAS_IAM_AUTHORITY_PASSWORD" atlas
ensure_login atlas_iam_worker_authority "$ATLAS_IAM_WORKER_AUTHORITY_PASSWORD" atlas
ensure_login atlas_etl_worker "$ATLAS_ETL_PASSWORD" reference
ensure_login atlas_iam_worker "$ATLAS_IAM_WORKER_PASSWORD" reference
ensure_login atlas_iam_executor "$ATLAS_EXECUTOR_PASSWORD" reference
psql -Xw -v ON_ERROR_STOP=1 --single-transaction -f /setup/atlas-grants.sql \
    -f /setup/iam-control.sql -f /setup/iam-provider.sql
psql -Xw -v ON_ERROR_STOP=1 --single-transaction -d reference -f /setup/reference-api-grants.sql \
    -f /setup/worker-grants.sql
psql -Xw -v ON_ERROR_STOP=1 -d reference -f /setup/iam-target.sql
