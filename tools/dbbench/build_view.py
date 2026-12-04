# -*- coding: utf-8 -*-
"""Build an offline Chart.js viewer from observed JSONL records; no invented values."""
import argparse,json,pathlib,hashlib
p=argparse.ArgumentParser();p.add_argument('--raw',required=True);p.add_argument('--out',required=True);p.add_argument('--chartjs',required=True);a=p.parse_args()
base=pathlib.Path(__file__).resolve().parent;raw=pathlib.Path(a.raw);dest=pathlib.Path(a.out);dest.mkdir(parents=True,exist_ok=True)
records=[];versions=[]
for engine in ('sqlite','postgres','mysql'):
 f=raw/(engine+'.jsonl')
 if not f.exists():raise SystemExit('Missing measured engine: '+engine)
 rows=[json.loads(l) for l in f.read_text().splitlines() if l.strip()]
 for n in (100000,1000000,3000000):
  for key in ('overview_24h','overview_30d','bounce_duration_30d','pages_rank_30d','entry_pages_30d','trend_30d','ingest_rows_per_sec','mixed_read_latency','mixed_write_rows_per_sec','load_rows_per_sec','table_and_indexes_bytes'):
   hits=[r for r in rows if r['rows']==n and r['metric']==key]
   if len(hits)!=1:raise SystemExit(f'Missing or duplicate {engine} {n} {key}')
   if key.endswith('_30d') or key=='overview_24h':
    if hits[0].get('status')!='timeout' and len(hits[0]['samples'])!=5:raise SystemExit('Expected 5 read samples')
 versions.append({'engine':engine,'version':next(r['details'] for r in rows if r['metric']=='version')})
 records+=rows
# Integer metric parity is exact. All engines must see the same input and reporting windows.
for n in (100000,1000000,3000000):
 for key in ('correctness_1d','correctness_30d'):
  values=[r['details'] for r in records if r['rows']==n and r['metric']==key]
  assert len(values)==3 and values[0]==values[1]==values[2],(n,key,values)
failures=[]
if (raw/'mysql-failure.json').exists():failures.append(json.loads((raw/'mysql-failure.json').read_text()))
data={'failures':failures,'date':'2026-11-10','machine':{'cpu':'Apple M5 Max','memory':'64 GiB','logical_cpus':18,'os':'macOS 27.3','description':'Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3'},'versions':versions,'records':records,'method':{'dataset':'fixed seed 20261110; 30 days; 66% of events on primary site; 90% pageviews; visits have 1/2/3/4 events','reads':'1 warmup + 5 timed samples; warm OS cache; direct SQL bypasses Plost result cache','writes':'one finite 2048-event burst; one writer; batches <=64; session lookup then row INSERT; no HTTP/GeoIP/queue timing','mixed':'6 readers x 5 queries overlapping one 2048-event writer burst, not steady state','cache':'SQLite 4MiB per connection; PostgreSQL shared_buffers 128MiB work_mem 4MiB; MySQL InnoDB buffer pool 128MiB','durability':'SQLite WAL/NORMAL baseline with a separate FULL write probe; PG synchronous_commit=on fsync=on; MySQL innodb_flush_log_at_trx_commit=1 binlog=off','storage':'event table and indexes; MySQL information_schema estimate; SQLite includes free pages after synthetic write probes','limitations':['No equal CPU or RAM caps','No OS-cold cache or disk-saturated test','No HTTP throughput or application queue latency','MySQL is SQL-only experimental adapter; not a supported backend','No production capacity inference','Event insertion order is not timestamp order: representative of shuffled history, may penalize table lookups compared with chronological append-only traffic','MySQL seed stages are estimated system table sizes rather than exact file bytes']},'source_sha256':hashlib.sha256((base/'main.go').read_bytes()).hexdigest()}
(dest/'results.json').write_text(json.dumps(data,ensure_ascii=False,indent=2))
chart=pathlib.Path(a.chartjs);licensepath=chart.parent.parent/'LICENSE.md';license=licensepath.read_text() if licensepath.exists() else 'Chart.js 4.5.1 MIT, Copyright Chart.js Contributors'
template=(base/'viewer.html').read_text();html=template.replace('__CHARTJS__',chart.read_text()).replace('__CHART_LICENSE__',license.replace('*/','* /')).replace('__DATA__',json.dumps(data,ensure_ascii=False).replace('<','\\u003c'))
assert '__DATA__' not in html and '__CHARTJS__' not in html
(dest/'index.html').write_text(html)
print(json.dumps({'file':str(dest/'index.html'),'bytes':len(html.encode()),'records':len(records),'integer_metric_parity':'passed'},ensure_ascii=False))
