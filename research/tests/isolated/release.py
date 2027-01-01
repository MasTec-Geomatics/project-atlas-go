"""Release only reconciled publications on the disposable Atlas research host."""
import csv
import os
import socket
import subprocess
import sys
from pathlib import Path

TABLES = {
    2: 'boundaries.counties',
    4: 'hydro.wetlands',
    5: 'hydro.flowlines',
    6: 'hydro.waterbodies',
    7: 'hydro.flood_fema',
    26: 'soils.map_units',
    30: 'soils.quaternary_faults',
    31: 'environment.critical_habitat',
    32: 'environment.critical_habitat_proposed',
    34: 'environment.risk_index_tracts',
    36: 'energy.transmission_lines_hifld',
    42: 'energy.retail_service_territories',
    71: 'transportation.railroads',
}


def release():
    if socket.gethostname().split('.')[0] != 'atlas-research' or Path.cwd() != Path('/opt/atlas-research'):
        raise SystemExit('Wrong research environment')
    if sys.argv[1:] not in ([], ['--apply']):
        raise SystemExit('Expected --apply or no arguments for dry run')
    evidence = Path('/var/lib/atlas-verification/runs.csv')
    with evidence.open() as file:
        rows = list(csv.reader(file))
        os.fsync(file.fileno())
    verified = []
    for eid, src, state, result, count in rows:
        if result == 'published' and int(src) in TABLES:
            if not (len(state) == 2 and state.isascii() and state.isalpha() and int(count) > 0):
                raise ValueError('Invalid publication evidence')
            verified.append(f"({int(eid)},{int(src)},'{state}',{int(count)})")
        elif result not in ('verified_empty', 'failed', 'published'):
            raise ValueError('Unresolved verification result')
    if not verified:
        return
    sql = [f"""
BEGIN;
SET LOCAL lock_timeout = '3s';
LOCK TABLE atlas_etl.executions IN SHARE MODE;
DO $$ BEGIN
 IF current_database() <> 'reference' OR current_user <> 'atlas_dev'
    OR (SELECT count(*) FROM boundaries.states) <> 51
    OR EXISTS (SELECT FROM atlas_etl.executions WHERE NOT federal_only
       OR requested_by IS DISTINCT FROM 'federal-verification'
       OR status IN ('running','reconciling'))
 THEN RAISE EXCEPTION 'Unexpected database or active worker'; END IF;
END $$;
CREATE TEMP TABLE verified(id bigint PRIMARY KEY, src int, state text, n bigint,
                           UNIQUE(src,state)) ON COMMIT DROP;
INSERT INTO verified VALUES {','.join(verified)};
"""]
    for src, table in TABLES.items():
        sql.append(f"""
LOCK TABLE ONLY {table} IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
 IF EXISTS (
    SELECT state, count(*) FROM ONLY {table} GROUP BY state
    EXCEPT
    SELECT v.state,v.n FROM verified v
    JOIN atlas_etl.executions e ON e.id=v.id AND e.state=v.state
    JOIN atlas_etl.publications p ON p.execution_id=e.id AND p.row_count=v.n
    JOIN atlas_etl.datasets d ON d.id=e.dataset_id
    JOIN atlas_etl.sources s ON s.dataset_id=d.id AND s.legacy_source_id=v.src
    WHERE v.src={src} AND e.status='succeeded'
      AND d.publication_schema||'.'||d.publication_table='{table}'
 ) THEN RAISE EXCEPTION 'Unverified data in {table}'; END IF;
 IF EXISTS (SELECT FROM ONLY {table} LIMIT 1) THEN
   RAISE NOTICE 'Verified {table}';
   {'TRUNCATE ONLY ' + table + ';' if sys.argv[1:] else ''}
 END IF;
END $$;
""")
    sql.append('COMMIT;' if sys.argv[1:] else 'ROLLBACK;')
    subprocess.run(['./manage', 'sql'], input=''.join(sql), text=True, check=True)


if __name__ == '__main__':
    release()
