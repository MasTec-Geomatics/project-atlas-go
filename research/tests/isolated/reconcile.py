import csv,json,pathlib,re,subprocess,sys
from pathlib import Path
def sql(query):
 p=subprocess.run(['./manage','sql'],input=query,text=True,check=True,capture_output=True)
 return list(csv.reader(p.stdout.splitlines(),delimiter='|'))
seeds={x['id']:x['layer'] for x in json.load(open("seeds.json"))}
assert len(seeds)==24
out=Path('/var/lib/atlas-verification')
out.mkdir(mode=0o700,exist_ok=True)
reports=out/'runs.csv'
past={}
if reports.exists():
 for r in csv.reader(reports.open()):
  past[int(r[0])]=r
rows=sql("""select e.id,s.legacy_source_id,e.state,e.status,coalesce(e.failure_category,''),coalesce(p.row_count,0),
exists(select 1 from atlas_etl.stage_runs r where r.execution_id=e.id and r.stage='publish' and r.status='succeeded' and r.output->>'empty'='true' and r.output->>'publication'='skipped'),
d.publication_schema||'.'||d.publication_table
from atlas_etl.executions e join atlas_etl.datasets d on e.dataset_id=d.id join atlas_etl.sources s on s.dataset_id=e.dataset_id left join atlas_etl.publications p on p.execution_id=e.id
where e.federal_only and e.requested_by='federal-verification' order by e.id""")
fips=json.load(open('fips.json'))
counts={r['state']:int(r['source_count']) for r in csv.DictReader(open('county_expected.csv'))}
pending={}
for eid,src,state,status,failure,count,empty,layer in rows:
 n=int(eid); src=int(src)
 assert seeds[src]==layer and re.fullmatch('[a-z_]+[.][a-z_]+',layer) and state in fips
 if n in past:continue
 if status in ('failed','canceled'):
  past[n]=[eid,src,state,'failed',failure or status]
 elif status=='succeeded':
  if empty=='t' and count=='0' and src not in (1,2,3):
   past[n]=[eid,src,state,'verified_empty',0]
  elif int(count)>0 and empty=='f':
   pending.setdefault(src,[]).append((eid,state,int(count)))
  else:past[n]=[eid,src,state,'mismatch',count]
for src,group in pending.items():
 census='count(distinct geoid),min(statefp),max(statefp),count(statefp)' if src in (1,2,3) else '0,null,null,0'
 states=','.join("'"+s+"'" for _,s,_ in group)
 q=f"""select state,count(*),count(*) filter(where st_isvalid(geom) and not st_isempty(geom) and st_srid(geom)=4326),{census} from {seeds[src]} where state in ({states}) group by state"""
 actual={a[0]:a[1:] for a in sql(q)}
 for eid,state,n in group:
  a=actual.get(state,[])
  ok=a[:2]==[str(n)]*2
  if src in (1,2,3):ok=ok and a[2:]==[str(n),fips[state],fips[state],str(n)]
  if src==1:ok=ok and n==1
  if src==2:ok=ok and counts[state]==n
  past[int(eid)]=[eid,src,state,'published' if ok else 'mismatch',n]
tmp=reports.with_suffix('.tmp')
with tmp.open('w') as dst:
 w=csv.writer(dst,lineterminator='\n')
 for n,r in sorted(past.items()):w.writerow(r)
tmp.replace(reports)
from collections import Counter
print(Counter((int(r[1]),r[3]) for r in past.values()))
print('outstanding',len(rows)-len(past))
