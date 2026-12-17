-- Run as the atlas owner after the IAM migrations and atlas-grants.sql.
GRANT CONNECT ON DATABASE atlas TO atlas_iam_worker;
GRANT USAGE ON SCHEMA atlas_auth,audit TO atlas_iam_worker;
GRANT SELECT (id,status,authentication_cutoff) ON atlas_auth.users TO atlas_iam_worker;
GRANT SELECT (id,user_id,issuer,subject,retired_at) ON atlas_auth.external_identities TO atlas_iam_worker;
GRANT SELECT ON atlas_auth.policy_activation, atlas_auth.effective_permissions TO atlas_iam_worker;
GRANT EXECUTE ON FUNCTION audit.deny_permission(bigint,text,text) TO atlas_iam_worker;
GRANT INSERT ON audit.iam_events TO atlas_iam_worker;
GRANT SELECT, INSERT (user_id,generation,actor_id,actor_link,key_hash,request_hash,action,urgent,
    desired,desired_group,setup_until), UPDATE (current_intent)
    ON atlas_auth.database_operations TO atlas_iam,atlas_iam_worker;
GRANT UPDATE (state,next_check,attempts,login,observed,observed_group,inherited,drift,terminated)
    ON atlas_auth.database_operations TO atlas_iam_worker;
GRANT SELECT, UPDATE (state) ON atlas_auth.database_suspensions TO atlas_iam_worker;
GRANT EXECUTE ON FUNCTION atlas_auth.suspend_database(bigint,uuid) TO atlas_iam_worker;
GRANT UPDATE (termination_receipt,recovery) ON atlas_auth.database_operations TO atlas_iam_worker;
GRANT EXECUTE ON FUNCTION atlas_auth.reconcile_suspension(uuid,bigint) TO atlas_iam_worker;
GRANT CONNECT ON DATABASE atlas TO atlas_iam_worker_authority;
GRANT USAGE ON SCHEMA atlas_auth TO atlas_iam_worker_authority;
GRANT EXECUTE ON FUNCTION atlas_auth.approve_transaction(text,integer,bytea,jsonb) TO atlas_iam_worker_authority;
GRANT EXECUTE ON FUNCTION atlas_auth.authorized_operation(uuid) TO atlas_iam,atlas_iam_worker;
SELECT atlas_auth.check_iam_login('atlas_iam_worker');
SELECT atlas_auth.check_iam_login('atlas_iam_worker_authority');
