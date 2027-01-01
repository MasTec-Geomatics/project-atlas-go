import csv, json, sys
from pathlib import Path

base = Path(__file__).resolve().parent
root = base.parents[2]
layers = json.loads((base/'layers.json').read_text())
import collections
folder=root/'research/reports'
with (base/'initial.csv').open() as file:
 rows={x['state']:x for x in csv.DictReader(file)}
assert len(rows)==51
errors={}
prev=0
for seq,i,state,outcome,value in csv.reader(open(sys.argv[1])):
 assert int(seq)>prev
 prev=int(seq)
 name=layers[i]
 assert name in rows[state]
 if outcome=='published':
  assert value.isdigit() and int(value)>0
  result=value
 elif outcome=='verified_empty':
  assert value=='0'
  result='empty'
 else:
  assert outcome in ('mismatch','failed') and value.replace('_','').isalnum()
  result='failed:'+value
 errors.pop((name,state),None)
 if result.startswith('failed'):errors[name,state]=value
 rows[state][name]=result
assert len(next(iter(rows.values())))==25
with open(folder/'federal-publications-2026-12-31.csv','w') as o:
 w=csv.DictWriter(o,fieldnames=list(next(iter(rows.values()))),lineterminator='\n')
 w.writeheader();w.writerows(rows.values())
with open(folder/'federal-counties-2026-12-31.csv','w') as o:
 w=csv.writer(o,lineterminator='\n')
 w.writerow(['state','source_count','published_count'])
 for rec in csv.DictReader((base/'county_expected.csv').open()):
  s=rec['state']
  assert rec['source_count']==rows[s]['boundaries.counties']
  w.writerow([s,rec['source_count'],rows[s]['boundaries.counties']])
values=[v for row in rows.values() for k,v in row.items() if k!='state']
print(collections.Counter('published' if v.isdigit() else v for v in values),sum(int(v) for v in values if v.isdigit()),'rows')
print('Remaining',sum(not(v.isdigit() or v=='empty') for v in values))
print(list(errors.items())[:8])
import re
p=root/'docs/federal-loader-checks.md'
s=p.read_text()
pub=sum(v.isdigit() for v in values)
empty=values.count("empty")
s=re.sub(r'\*\*[0-9]+ publications\*\* contained [0-9,]+ valid rows. \*\*[0-9]+ confirmed empty selections\*\* made no replacement. \*\*[0-9]+ selections remain unverified\*\*',f'**{pub} publications** contained {sum(int(v) for v in values if v.isdigit()):,} valid rows. **{empty} confirmed empty selections** made no replacement. **{len(values)-pub-empty} selections remain unverified**',s)
p.write_text(s)
