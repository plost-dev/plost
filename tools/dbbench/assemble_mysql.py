# -*- coding: utf-8 -*-
"""Assemble a partial failed run and explicit isolated probes without inventing timings."""
import json,pathlib,sys
raw=pathlib.Path(sys.argv[1]);base=raw/'mysql-first-attempt.jsonl'
if not base.exists():(raw/'mysql.jsonl').rename(base)
records={}
for name in ['mysql-first-attempt.jsonl','mysql-trend.jsonl','mysql-writes.jsonl']:
 p=raw/name
 if not p.exists():raise SystemExit('Missing probe file: '+name)
 for line in p.read_text().splitlines():
  d=json.loads(line);key=(d['rows'],d['metric'])
  if key not in records:
   d['source_file']=name;records[key]=d
f=json.loads((raw/'mysql-failure.json').read_text())
for failure in f['failures']:
 key=(3000000,failure['metric'])
 if key not in records:
  records[key]={'engine':'mysql','rows':3000000,'metric':failure['metric'],'unit':'ms','samples':[],'median':None,'status':'timeout','threshold_ms':failure['threshold_ms'],'details':failure,'source_file':'mysql-failure.json'}
(raw/'mysql.jsonl').write_text(''.join(json.dumps(d,ensure_ascii=False)+'\n' for d in records.values()))
print('Assembled',len(records),'records; failed queries remain null')
