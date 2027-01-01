import csv,shutil,socket,subprocess,time,pathlib
assert socket.gethostname().split('.')[0]=='atlas-research'
def sql(q):
 return subprocess.run(['./manage','sql'],input=q,text=True,capture_output=True,check=True).stdout.strip()
areas='DC RI DE CT NH VT MA NJ MD HI WV SC ME IN KY TN VA OH PA NY NC WI IL IA MI MN MO GA FL AL MS LA AR OK KS NE SD ND WA ID OR WY CO AZ NM NV UT MT CA TX AK'.split()
assert len(set(areas))==len(areas)==51
def cycle():
 free=shutil.disk_usage('/').free//2**30
 print('free GiB',free,flush=True)
 if free<14:
  subprocess.run(['docker','stop','-t','210','atlas-research-worker-1'],check=True)
  return False
 if int(sql("select count(*) from atlas_etl.executions where status in ('running','queued');")):
  return True
 subprocess.run(['flock','/run/atlas-check.lock','python3','reconcile.py'],check=True)
 subprocess.run(['python3','release.py','--apply'],check=True)
 free=shutil.disk_usage('/').free//2**30
 latest={}
 with open('/var/lib/atlas-verification/runs.csv') as f:
  for eid,src,area,outcome,n in csv.reader(f):
   latest[int(src),area]=outcome
 if free<26 or 'mismatch' in latest.values():return False
 for area in areas:
  for src in (4,5,6,7,26):
   if (src,area) in latest:continue
   if any(s==src and v=='failed' for (s,a),v in latest.items()):continue
   print('submitting',src,area,flush=True)
   subprocess.run(['./manage','load',str(src),area],stdin=subprocess.DEVNULL,check=True)
   return True
 return False
while cycle():time.sleep(120)
