#!/bin/sh
# Only for the local Compose cluster, after both migration jobs finish.
set -eu
if [ "$ATLAS_API_PASSWORD" = "$ATLAS_IAM_PASSWORD" ] ||
    [ "$ATLAS_API_PASSWORD" = "$PGPASSWORD" ] || [ "$ATLAS_IAM_PASSWORD" = "$PGPASSWORD" ]; then
    echo "Use distinct owner, API and IAM passwords" >&2
    exit 1
fi

ensure_login() {
    # Only the two fixed role names below enter SQL. Never interpolate passwords.
    exists=$(psql -XwAt -v ON_ERROR_STOP=1 -c "SELECT 1 FROM pg_roles WHERE rolname='$1'")
    if [ -z "$exists" ]; then
        # psql hashes the password before sending it to the server.
        printf '%s\n%s\n' "$2" "$2" | psql -Xw -v ON_ERROR_STOP=1 --single-transaction \
            -c "CREATE ROLE $1 LOGIN" -c "\\password $1"
    fi
    # Do not rotate existing credentials or reuse a privileged cluster login.
    PGUSER="$1" PGPASSWORD="$2" psql -XwAt -v ON_ERROR_STOP=1 -c "
        SELECT NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls
            OR EXISTS (SELECT FROM pg_auth_members WHERE member=pg_roles.oid))
        FROM pg_roles WHERE rolname=current_user" | grep -qx t
}

ensure_login atlas_api "$ATLAS_API_PASSWORD"
ensure_login atlas_iam "$ATLAS_IAM_PASSWORD"
psql -Xw -v ON_ERROR_STOP=1 --single-transaction -f /setup/atlas-grants.sql
psql -Xw -v ON_ERROR_STOP=1 --single-transaction -d reference -f /setup/reference-api-grants.sql
