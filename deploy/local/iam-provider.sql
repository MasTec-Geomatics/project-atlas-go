-- Apply on atlas as the owner after migrations and IAM worker login setup.
GRANT USAGE ON SCHEMA atlas_auth TO atlas_iam_worker;
GRANT SELECT, UPDATE (confirmed) ON atlas_auth.provider_retries TO atlas_iam_worker;
GRANT SELECT ON atlas_auth.provider_revocations TO atlas_iam_worker;
GRANT SELECT (id,status,deactivation_id) ON atlas_auth.users TO atlas_iam_worker;
GRANT SELECT (id,user_id,issuer,subject) ON atlas_auth.external_identities TO atlas_iam_worker;
