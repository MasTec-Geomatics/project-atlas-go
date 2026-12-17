-- Explicit cluster administrator step on reference, outside ordinary migrations.
-- Group/data privileges and the executor login are provisioned separately.
BEGIN;
SET LOCAL search_path = pg_catalog, pg_temp;
DO $$
BEGIN
    IF current_database() <> 'reference' THEN
        RAISE EXCEPTION 'install the IAM target on reference only';
    END IF;
    IF to_regnamespace('atlas_iam') IS NULL THEN
        -- Never adopt pre-existing elevated roles.
        CREATE ROLE atlas_role_owner NOLOGIN CREATEROLE NOINHERIT;
        CREATE ROLE atlas_signal_owner NOLOGIN NOINHERIT;
        GRANT reference_reader, reference_maintainer TO atlas_role_owner
            WITH ADMIN TRUE, SET FALSE, INHERIT FALSE;
        GRANT pg_signal_backend TO atlas_signal_owner WITH INHERIT TRUE, SET FALSE;
        GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO atlas_role_owner;
        CREATE SCHEMA atlas_iam;
        CREATE TABLE atlas_iam.binding AS
            SELECT system_identifier, d.oid AS database_id,
                'atlas_role_owner'::regrole::oid AS manager,
                'atlas_signal_owner'::regrole::oid AS signaler,
                'atlas_iam_executor'::regrole::oid AS executor,
                'reference_reader'::regrole::oid AS reader,
                'reference_maintainer'::regrole::oid AS maintainer
            FROM pg_control_system(), pg_database d WHERE d.datname=current_database();
    ELSIF NOT EXISTS (SELECT FROM pg_namespace WHERE nspname='atlas_iam' AND nspowner=current_user::regrole) THEN
        RAISE EXCEPTION 'unexpected IAM schema owner';
    END IF;
END $$;

ALTER ROLE atlas_iam_executor SET log_parameter_max_length=0;
ALTER ROLE atlas_iam_executor SET log_parameter_max_length_on_error=0;
CREATE TABLE IF NOT EXISTS atlas_iam.accounts (
    employee bigint PRIMARY KEY CHECK (employee>0),
    role_id oid UNIQUE,
    generation bigint NOT NULL CHECK (generation>0),
    member_of text NOT NULL CHECK (member_of IN ('','reference_reader','reference_maintainer')),
    enabled boolean NOT NULL
);
CREATE TABLE IF NOT EXISTS atlas_iam.receipts (
    operation uuid PRIMARY KEY,
    employee bigint NOT NULL REFERENCES atlas_iam.accounts,
    generation bigint NOT NULL,
    action text NOT NULL,
    target_group text NOT NULL,
    stage text NOT NULL CHECK (stage IN ('drain','applied')),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (employee,generation)
);
-- Top-level transaction identity also fences changes made in a savepoint.
ALTER TABLE atlas_iam.receipts
    ADD COLUMN IF NOT EXISTS issued_in xid8 NOT NULL DEFAULT pg_current_xact_id(),
    ADD COLUMN IF NOT EXISTS drain_wait text[];
-- A detection records the observer, not a purported out-of-band actor.
CREATE TABLE IF NOT EXISTS atlas_iam.events (
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    observer name NOT NULL DEFAULT session_user,
    employee bigint NOT NULL,
    generation bigint,
    operation uuid UNIQUE,
    origin text NOT NULL CHECK (origin IN ('managed','observed')),
    action text NOT NULL CHECK (action IN ('create','assign','setup','rotate','reset','disable','remove','reenable','binding','privileges')),
    expected_group text,
    observed_group text,
    expected_login boolean,
    observed_login boolean,
    CHECK ((origin='managed')=(operation IS NOT NULL))
);
REVOKE ALL ON SCHEMA atlas_iam FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA atlas_iam FROM PUBLIC, atlas_iam_executor;
GRANT USAGE ON SCHEMA atlas_iam TO atlas_role_owner, atlas_signal_owner, atlas_iam_executor;
GRANT SELECT ON atlas_iam.accounts,atlas_iam.receipts TO atlas_role_owner,atlas_signal_owner;
GRANT SELECT ON atlas_iam.binding TO atlas_role_owner;
GRANT INSERT ON atlas_iam.events TO atlas_role_owner;
GRANT INSERT,UPDATE ON atlas_iam.accounts TO atlas_role_owner;
GRANT INSERT ON atlas_iam.receipts TO atlas_role_owner;
GRANT UPDATE(stage,drain_wait) ON atlas_iam.receipts TO atlas_signal_owner;

-- Called by both routine owners, including before session signaling.
CREATE OR REPLACE FUNCTION atlas_iam.trusted() RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT EXISTS (
        SELECT FROM atlas_iam.binding b, pg_control_system() c
        WHERE b.system_identifier=c.system_identifier
          AND b.database_id=(SELECT oid FROM pg_database WHERE datname='reference' AND datname=current_database())
          AND b.reader=to_regrole('reference_reader') AND b.maintainer=to_regrole('reference_maintainer')
          AND b.manager=to_regrole('atlas_role_owner') AND b.signaler=to_regrole('atlas_signal_owner')
          AND b.executor=to_regrole('atlas_iam_executor')
          AND NOT EXISTS (
              SELECT FROM pg_roles r WHERE r.oid IN (b.manager,b.signaler,b.executor,b.reader,b.maintainer)
              AND (r.rolsuper OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls
                   OR r.rolcreaterole<>(r.oid=b.manager) OR r.rolcanlogin<>(r.oid=b.executor)
                   OR (r.oid IN (b.manager,b.signaler) AND r.rolinherit)))
          AND NOT EXISTS (
              SELECT FROM pg_auth_members m
              WHERE m.roleid IN (b.manager,b.signaler,b.executor)
                 OR m.member=b.executor
                 OR (m.member=b.signaler AND (m.roleid<>'pg_signal_backend'::regrole OR m.admin_option OR m.set_option))
                 OR (m.member=b.manager AND (m.set_option OR m.inherit_option OR NOT m.admin_option OR
                     (m.roleid NOT IN (b.reader,b.maintainer) AND NOT EXISTS (
                          SELECT FROM atlas_iam.accounts a WHERE a.role_id=m.roleid)))))
          AND pg_has_role(b.signaler,'pg_signal_backend','USAGE')
          AND (SELECT count(*) FROM pg_auth_members WHERE member=b.manager AND roleid IN (b.reader,b.maintainer))=2
          AND NOT EXISTS (
              SELECT FROM pg_class t, aclexplode(t.relacl)
              WHERE t.relnamespace='atlas_iam'::regnamespace AND grantee NOT IN (t.relowner,b.manager,b.signaler))
          AND NOT EXISTS (
              SELECT FROM pg_attribute a JOIN pg_class t ON a.attrelid=t.oid, aclexplode(a.attacl)
              WHERE t.relnamespace='atlas_iam'::regnamespace AND grantee NOT IN (t.relowner,b.manager,b.signaler))
          AND NOT EXISTS (
              SELECT FROM pg_proc p WHERE pronamespace='atlas_iam'::regnamespace
              AND (NOT prosecdef OR p.proowner<>CASE WHEN p.proname='drain' THEN b.signaler ELSE b.manager END
                   OR NOT coalesce('search_path=pg_catalog, pg_temp'=ANY(proconfig),false)
                   OR EXISTS (SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner)))
                       WHERE grantee NOT IN (p.proowner,b.executor,b.signaler))))
          AND NOT EXISTS (
              SELECT FROM pg_namespace n, aclexplode(coalesce(n.nspacl,acldefault('n',n.nspowner)))
              WHERE n.nspname='atlas_iam' AND privilege_type='CREATE' AND grantee<>n.nspowner)
    )
$$;

-- Return only known group names. Unknown identity or OID replacement never
-- authorizes action, even when the replacement happens to have the same name.
CREATE OR REPLACE FUNCTION atlas_iam.inspect(person bigint) RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    login_name text := 'atlas_qgis_' || person;
    a atlas_iam.accounts;
    b atlas_iam.binding;
    r pg_roles;
    receipt atlas_iam.receipts;
    active integer[];
    live boolean;
    unresolved boolean;
    actual text := '';
    inherited text[] := '{}';
    drift boolean;
BEGIN
    IF person IS NULL OR person<=0 THEN RAISE EXCEPTION 'invalid employee'; END IF;
    PERFORM pg_advisory_xact_lock(person);
    SELECT * INTO a FROM atlas_iam.accounts WHERE employee=person;
    SELECT * INTO r FROM pg_roles WHERE rolname=login_name;
    SELECT * INTO receipt FROM atlas_iam.receipts WHERE employee=person AND generation=a.generation;
    IF NOT atlas_iam.trusted() OR r.oid IS DISTINCT FROM a.role_id
        OR (a.employee IS NOT NULL AND receipt.operation IS NULL) THEN
        INSERT INTO atlas_iam.events(employee,generation,origin,action)
            VALUES(person,a.generation,'observed','binding');
        RETURN jsonb_build_object('Drift',true);
    END IF;
    IF r.oid IS NULL THEN
        RETURN jsonb_build_object('Generation',coalesce(a.generation,0),'Terminated',true,
            'OperationID',receipt.operation,'Stage',receipt.stage);
    END IF;
    SELECT * INTO STRICT b FROM atlas_iam.binding;
    IF EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid AND roleid=b.maintainer) THEN
        actual:='reference_maintainer';
        IF pg_has_role(r.oid,b.reader,'USAGE') THEN inherited:=ARRAY['reference_reader']; END IF;
    ELSIF EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid AND roleid=b.reader) THEN
        actual:='reference_reader';
    END IF;
    drift := r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls
        OR NOT r.rolinherit OR r.rolcanlogin<>a.enabled OR actual<>a.member_of
        OR EXISTS (SELECT FROM pg_auth_members m WHERE
            (m.roleid=r.oid AND m.member<>b.manager)
            OR (m.member=r.oid AND (m.roleid<>to_regrole(nullif(actual,'')) OR m.roleid NOT IN (b.reader,b.maintainer)
                OR m.admin_option OR m.set_option OR NOT m.inherit_option OR m.grantor<>b.manager))
            OR m.member=b.reader OR (m.member=b.maintainer AND (m.roleid<>b.reader OR m.admin_option)))
        OR NOT EXISTS (SELECT FROM pg_auth_members WHERE member=b.manager AND roleid=r.oid AND admin_option)
        -- Shared dependencies also expose direct grants, policies and ownership
        -- in databases the executor has no right to connect to.
        OR EXISTS (SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass AND refobjid=r.oid
            AND classid<>'pg_auth_members'::regclass AND deptype IN ('o','a','i','r'))
        OR EXISTS (SELECT FROM pg_database WHERE datname='atlas' AND has_database_privilege(r.oid,oid,'CONNECT'))
        OR has_database_privilege(r.oid,b.database_id,'CREATE,TEMP')
        OR (actual<>'' AND NOT has_database_privilege(r.oid,b.database_id,'CONNECT'))
        OR EXISTS (SELECT FROM pg_namespace WHERE
            (nspname IN ('atlas_iam','atlas_etl','atlas_jobs','staging','atlas_iam_jobs') AND has_schema_privilege(r.oid,oid,'USAGE'))
            OR (nspname NOT LIKE 'pg_%' AND has_schema_privilege(r.oid,oid,'CREATE')));
    IF drift THEN
        INSERT INTO atlas_iam.events(employee,generation,origin,action,expected_group,observed_group,expected_login,observed_login)
            VALUES(person,a.generation,'observed','privileges',a.member_of,actual,a.enabled,r.rolcanlogin);
    END IF;
    -- PostgreSQL publishes database and user together. A connected
    -- autovacuum worker has a database but never publishes a user.
    -- Sample startup transactions before refreshing activity. A session
    -- finishing startup between samples will have published its identity.
    IF NOT r.rolcanlogin AND receipt.stage='applied' THEN
        FOR attempt IN 1..5 LOOP
            active:=ARRAY(SELECT pid FROM pg_locks WHERE locktype='virtualxid' AND granted);
            PERFORM pg_stat_clear_snapshot();
            SELECT coalesce(bool_or(usesysid=r.oid),false),
                bool_or(usesysid IS NULL AND datid IS NULL AND pid=ANY(active))
            INTO live,unresolved FROM pg_stat_activity;
            EXIT WHEN live OR NOT unresolved OR attempt=5;
            PERFORM pg_sleep(0.025);
        END LOOP;
    END IF;
    RETURN jsonb_build_object('Login',login_name,'Group',actual,'Inherited',inherited,
        'OperationID',receipt.operation,'Stage',receipt.stage,
        'Generation',a.generation,'Enabled',r.rolcanlogin,'Drift',drift,
        'Unresolved',unresolved AND NOT live,
        'Terminated',active IS NOT NULL AND NOT live AND NOT unresolved);
END $$;

CREATE OR REPLACE FUNCTION atlas_iam.apply_change(
    person bigint, op uuid, version bigint, command text, desired text, verifier text
) RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp
SET createrole_self_grant='' AS $$
DECLARE
    login_name text := 'atlas_qgis_' || person;
    a atlas_iam.accounts;
    receipt atlas_iam.receipts;
    snapshot jsonb;
    credential boolean := command IN ('setup','rotate');
    revoke_all boolean := command IN ('disable','remove') OR (command='assign' AND desired='');
    stage_name text := 'applied';
BEGIN
    IF person IS NULL OR person<=0 OR version IS NULL OR version<=0 OR op IS NULL
        OR command IS NULL OR command NOT IN ('create','assign','setup','rotate','reset','disable','remove','reenable')
        OR desired IS NULL OR desired NOT IN ('','reference_reader','reference_maintainer')
        OR (revoke_all AND desired<>'') OR verifier IS NULL OR (NOT credential AND verifier<>'')
        OR current_setting('transaction_isolation')<>'read committed'
    THEN RETURN 'invalid'; END IF;

    PERFORM pg_advisory_xact_lock(person);
    SELECT * INTO a FROM atlas_iam.accounts WHERE employee=person;
    snapshot:=atlas_iam.inspect(person);
    IF (snapshot->>'Drift')::boolean AND (NOT revoke_all OR snapshot->>'Login' IS NULL) THEN RETURN 'drift'; END IF;
    SELECT * INTO receipt FROM atlas_iam.receipts WHERE operation=op;
    IF FOUND THEN
        IF NOT credential AND receipt.employee=person AND receipt.generation=version
            AND version=a.generation AND receipt.action=command AND receipt.target_group=desired
        THEN RETURN receipt.stage; END IF;
        RETURN 'stale';
    END IF;
    IF version<=a.generation OR (NOT revoke_all AND EXISTS (
        SELECT FROM atlas_iam.receipts WHERE employee=person AND generation=a.generation AND stage='drain'))
    THEN RETURN 'stale'; END IF;

    IF command IN ('reenable','setup') AND (snapshot->>'Terminated')::boolean IS NOT TRUE THEN
        -- A blocked setup can be attempted anew only when the sole issue
        -- is an unpublished session. Never relax the termination barrier.
        IF command='setup' AND (snapshot->>'Unresolved')::boolean AND NOT a.enabled
           AND desired<>'' AND desired=a.member_of THEN
            RETURN 'setup_blocked';
        END IF;
        RETURN 'invalid';
    END IF;
    IF command='create' AND a.generation IS NOT NULL THEN RETURN 'invalid'; END IF;
    IF command='create' OR (command='reenable' AND a.role_id IS NULL AND a.generation IS NOT NULL) THEN
        EXECUTE format('CREATE ROLE %I NOLOGIN INHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD NULL',login_name);
        a.role_id:=to_regrole(login_name);
        a.member_of:='';
        a.enabled:=false;
    ELSIF a.role_id IS NULL THEN
        IF NOT revoke_all THEN RETURN 'invalid'; END IF;
        a.enabled:=false;
    ELSIF credential THEN
        IF desired='' OR desired<>a.member_of OR a.enabled<>(command='rotate')
            OR verifier !~ '^SCRAM-SHA-256\$32768:[A-Za-z0-9+/]{22}==\$[A-Za-z0-9+/]{43}=:[A-Za-z0-9+/]{43}=$'
            OR current_setting('log_parameter_max_length')<>'0'
            OR current_setting('log_parameter_max_length_on_error')<>'0'
            OR system_user IS NULL OR system_user NOT LIKE 'scram-sha-256:%'
        THEN RETURN 'invalid'; END IF;
        -- Utility statements cannot bind parameters. Never propagate error
        -- context from generated DDL, which may contain the verifier.
        BEGIN
            EXECUTE format('ALTER ROLE %I LOGIN PASSWORD %L',login_name,verifier);
        EXCEPTION WHEN query_canceled OR OTHERS THEN
            RAISE EXCEPTION 'credential change unavailable';
        END;
        a.enabled:=true;
    ELSIF command='reenable' THEN
        IF a.enabled THEN RETURN 'invalid'; END IF;
    ELSIF command='reset' OR revoke_all OR (command='assign' AND a.member_of='reference_maintainer' AND desired='reference_reader') THEN
        IF command='reset' AND desired<>a.member_of THEN RETURN 'invalid'; END IF;
        EXECUTE format('ALTER ROLE %I NOLOGIN PASSWORD NULL',login_name);
        a.enabled:=false;
        stage_name:='drain';
    END IF;

    IF a.role_id IS NOT NULL AND (a.member_of<>desired OR revoke_all) THEN
        IF EXISTS (SELECT FROM pg_auth_members WHERE member=a.role_id AND roleid='reference_reader'::regrole) THEN
            EXECUTE format('REVOKE reference_reader FROM %I',login_name);
        END IF;
        IF EXISTS (SELECT FROM pg_auth_members WHERE member=a.role_id AND roleid='reference_maintainer'::regrole) THEN
            EXECUTE format('REVOKE reference_maintainer FROM %I',login_name);
        END IF;
        IF desired<>'' THEN
            EXECUTE format('GRANT %I TO %I WITH INHERIT TRUE, SET FALSE',desired,login_name);
        END IF;
    END IF;
    INSERT INTO atlas_iam.accounts(employee,role_id,generation,member_of,enabled)
        VALUES(person,a.role_id,version,desired,a.enabled)
        ON CONFLICT(employee) DO UPDATE SET role_id=excluded.role_id,generation=excluded.generation,
            member_of=excluded.member_of,enabled=excluded.enabled;
    INSERT INTO atlas_iam.receipts(operation,employee,generation,action,target_group,stage)
        VALUES(op,person,version,command,desired,stage_name);
    INSERT INTO atlas_iam.events(employee,generation,operation,origin,action,expected_group,observed_group,expected_login,observed_login)
        VALUES(person,version,op,'managed',command,desired,snapshot->>'Group',a.enabled,(snapshot->>'Enabled')::boolean);
    IF a.role_id IS DISTINCT FROM to_regrole(login_name)
        OR (NOT revoke_all AND (atlas_iam.inspect(person)->>'Drift')::boolean)
    THEN RAISE EXCEPTION 'unsafe role change'; END IF;
    RETURN stage_name;
END $$;

CREATE OR REPLACE FUNCTION atlas_iam.drain(person bigint, op uuid) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    target oid;
    backend integer;
    waiting text[];
    unresolved boolean;
    active integer[];
BEGIN
    -- Session signals cannot be rolled back. Recheck the current receipt
    -- after acquiring the account lock, never a transaction-old snapshot.
    IF current_setting('transaction_isolation')<>'read committed' THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(person);
    SELECT a.role_id,x.drain_wait INTO target,waiting FROM atlas_iam.accounts a
        JOIN atlas_iam.receipts x USING(employee,generation)
        JOIN pg_roles r ON r.oid=a.role_id
        WHERE a.employee=person AND x.operation=op AND x.stage='drain'
            AND x.issued_in<>pg_current_xact_id()
            AND NOT a.enabled AND NOT r.rolcanlogin AND r.rolname='atlas_qgis_'||person;
    IF NOT FOUND OR NOT atlas_iam.trusted() THEN RETURN false; END IF;
    -- PostgreSQL 18 starts a transaction before checking LOGIN and only
    -- releases its virtualxid after publishing usesysid. Freeze the first
    -- post-commit set across retries so newer connections cannot extend it.
    IF waiting IS NULL THEN
        waiting:=ARRAY(SELECT virtualxid FROM pg_locks WHERE locktype='virtualxid' AND granted);
        UPDATE atlas_iam.receipts SET drain_wait=waiting WHERE operation=op;
    END IF;
    FOR attempt IN 1..16 LOOP
        active:=ARRAY(SELECT pid FROM pg_locks
            WHERE locktype='virtualxid' AND granted AND virtualxid=ANY(waiting));
        PERFORM pg_stat_clear_snapshot();
        SELECT min(pid) FILTER (WHERE usesysid=target),
            bool_or(usesysid IS NULL AND datid IS NULL AND pid=ANY(active))
        INTO backend,unresolved FROM pg_stat_activity;
        IF backend IS NOT NULL THEN
            -- A positive timeout waits for actual exit. Always rescan.
            IF NOT pg_terminate_backend(backend,250) THEN RETURN false; END IF;
        ELSIF unresolved THEN
            PERFORM pg_sleep(0.025);
        ELSE
            UPDATE atlas_iam.receipts SET stage='applied',drain_wait=NULL WHERE operation=op;
            RETURN true;
        END IF;
    END LOOP;
    RETURN false;
END $$;

ALTER FUNCTION atlas_iam.trusted() OWNER TO atlas_role_owner;
ALTER FUNCTION atlas_iam.inspect(bigint) OWNER TO atlas_role_owner;
ALTER FUNCTION atlas_iam.apply_change(bigint,uuid,bigint,text,text,text) OWNER TO atlas_role_owner;
ALTER FUNCTION atlas_iam.drain(bigint,uuid) OWNER TO atlas_signal_owner;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA atlas_iam FROM PUBLIC;
GRANT EXECUTE ON FUNCTION atlas_iam.trusted() TO atlas_signal_owner;
GRANT EXECUTE ON FUNCTION atlas_iam.inspect(bigint),
    atlas_iam.apply_change(bigint,uuid,bigint,text,text,text),
    atlas_iam.drain(bigint,uuid) TO atlas_iam_executor;
DO $$
BEGIN
    IF NOT atlas_iam.trusted() THEN RAISE EXCEPTION 'unsafe IAM installation'; END IF;
END $$;
COMMIT;
